package roles

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/cosmwasm"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/ethereum"
	"github.com/tessera-bridge/tessera/internal/indexer"
	"github.com/tessera-bridge/tessera/internal/store"
	"github.com/tessera-bridge/tessera/internal/tendermint"
)

// Executor proves and executes waiting messages in both directions and earns their fees
// (SPEC §5). Any number of executors may run: an inbox executes a message once, and the
// loser of a race sees AlreadyExecuted, which counts as done.
type Executor struct {
	dep     *deployments.Deployment
	st      *store.Store
	m       *Metrics
	sender  *evm.Sender      // Neutron → Sepolia
	lc      *tmClient        // Neutron → Sepolia
	inbox   abi.ABI          // Sepolia TesseraInbox
	neu     *cosmos.Client   // both directions
	signer  *cosmwasm.Signer // Sepolia → Neutron
	outbox  []byte           // Neutron outbox, 32 bytes
	retries *backoff
}

// NewExecutor builds an executor for one deployment.
func NewExecutor(dep *deployments.Deployment, st *store.Store, m *Metrics, sender *evm.Sender, neu *cosmos.Client, signer *cosmwasm.Signer) (*Executor, error) {
	outbox, err := dep.Neutron.Contract(dep.Neutron.Contracts.Outbox)
	if err != nil {
		return nil, err
	}
	return &Executor{
		dep: dep, st: st, m: m, sender: sender, neu: neu, signer: signer, outbox: outbox,
		lc:      newTMClient(sender.Client(), dep.Sepolia.Contracts.TendermintLightClient),
		inbox:   contracts.MustABI(contracts.Inbox),
		retries: newBackoff(),
	}, nil
}

// Name implements Role.
func (*Executor) Name() string { return "executor" }

// Step implements Role.
func (e *Executor) Step(ctx context.Context) error {
	return errors.Join(e.toSepolia(ctx), e.toNeutron(ctx))
}

// message rebuilds a waiting message from the index and checks it hashes to its ID.
func (e *Executor) message(p store.PendingMessage, src, dst common.Hash) (contracts.Message, error) {
	m := indexer.Message{
		Version: 1, SrcDomain: src, SrcApp: p.SrcApp, Nonce: p.Nonce,
		DstDomain: dst, DstApp: p.DstApp, Payload: p.Payload,
	}
	if m.ID() != p.ID {
		return contracts.Message{}, fmt.Errorf("message %x: indexed fields do not hash to its id", p.ID)
	}
	return contracts.Message{
		Version: m.Version, SrcDomain: m.SrcDomain, SrcApp: m.SrcApp, Nonce: m.Nonce,
		DstDomain: m.DstDomain, DstApp: m.DstApp, Payload: m.Payload,
	}, nil
}

// toSepolia executes Neutron → Sepolia messages against the light client's newest
// finalized height (SPEC §5.3): the outbox commitment is proven at height h-1 against the
// app hash in header h.
func (e *Executor) toSepolia(ctx context.Context) error {
	msgs, err := pendingMessages(ctx, e.st, store.Neutron)
	if err != nil || len(msgs) == 0 {
		return err
	}
	// A frozen client refuses every proof. Waiting here, rather than failing each message,
	// keeps their retries from backing off, so delivery resumes as soon as it is recovered.
	if frozen, err := e.lc.frozen(ctx); err != nil {
		return err
	} else if frozen {
		e.m.alerts.WithLabelValues(e.Name(), "client_frozen").Inc()
		return nil
	}
	h, err := e.lc.latestHeight(ctx)
	if err != nil {
		return err
	}
	var cs contracts.ConsensusState
	now := time.Now()
	for _, p := range msgs {
		if p.SentBlock+1 > h || !e.retries.ready(p.ID, now) {
			continue // waiting for the header-relay, or backing off
		}
		if cs.TimestampNs == 0 {
			if cs, err = e.lc.consensusState(ctx, h); err != nil {
				return err
			}
		}
		if err := e.executeOnSepolia(ctx, p, h, cs); err != nil {
			d := e.retries.failed(p.ID, now)
			slog.Warn("message execution failed; backing off", "id", common.Hash(p.ID), "to", "sepolia", "retry_in", d, "err", err)
		}
	}
	return nil
}

func (e *Executor) executeOnSepolia(ctx context.Context, p store.PendingMessage, h uint64, cs contracts.ConsensusState) error {
	inbox := e.dep.Sepolia.Contracts.Inbox
	if done, err := e.executedOnSepolia(ctx, p.ID); err != nil {
		return err
	} else if done {
		e.retries.done(p.ID)
		return nil // executed by someone; the indexer records it
	}
	msg, err := e.message(p, e.dep.Neutron.Domain, e.dep.Sepolia.Domain)
	if err != nil {
		return err
	}
	key := tendermint.CommitmentKey(e.outbox, p.ID)
	res, err := e.neu.ABCIQuery(ctx, "/store/wasm/key", key, int64(h)-1, true) // #nosec G115 -- heights fit
	if err != nil {
		return err
	}
	if !bytes.Equal(res.Value, tendermint.CommitmentValue) || res.Height != int64(h)-1 || res.ProofOps == nil { // #nosec G115
		return fmt.Errorf("outbox commitment not present at height %d", h-1)
	}
	proof, err := tendermint.FlattenWasmProof(res.ProofOps.Ops, key, res.Value, cs.AppHash[:])
	if err != nil {
		return err
	}
	rcpt, err := e.sender.Send(ctx, inbox, e.inbox, nil, "execute", msg, h, proof)
	if err != nil {
		if err := lostRace(err, func() (bool, error) { return e.executedOnSepolia(ctx, p.ID) }); err != nil {
			return err
		}
		e.retries.done(p.ID)
		slog.Info("message already executed by another executor", "id", common.Hash(p.ID), "to", "sepolia")
		return nil
	}
	e.retries.done(p.ID)
	e.m.actions.WithLabelValues(e.Name(), "execute_on_sepolia").Inc()
	slog.Info("message executed", "id", common.Hash(p.ID), "to", "sepolia", "height", h, "tx", rcpt.TxHash, "gas", rcpt.GasUsed)
	return nil
}

// lostRace clears the error of an execution that failed because another executor was first.
// Two of them estimating in the same block both pass; the second one's transaction then
// reverts on-chain, without a reason, so the inbox having the message settles it.
func lostRace(sendErr error, executed func() (bool, error)) error {
	if contracts.IsRevert(sendErr, "AlreadyExecuted") {
		return nil
	}
	done, err := executed()
	switch {
	case err != nil:
		return errors.Join(sendErr, err)
	case done:
		return nil
	default:
		return sendErr
	}
}

// executedOnSepolia reads whether the Sepolia inbox has executed the message.
func (e *Executor) executedOnSepolia(ctx context.Context, id [32]byte) (bool, error) {
	out, err := e.sender.Client().Call(ctx, e.dep.Sepolia.Contracts.Inbox, e.inbox, "executed", id)
	if err != nil {
		return false, err
	}
	done, ok := out[0].(bool)
	if !ok {
		return false, errors.New("unexpected result of TesseraInbox.executed")
	}
	return done, nil
}

// neutronMessage is tessera_types::Message in JSON (hex without 0x, nonce as a string).
type neutronMessage struct {
	Version   uint8  `json:"version"`
	SrcDomain string `json:"src_domain"`
	SrcApp    string `json:"src_app"`
	Nonce     string `json:"nonce"`
	DstDomain string `json:"dst_domain"`
	DstApp    string `json:"dst_app"`
	Payload   string `json:"payload"`
}

// lcStore is the eth-light-client Store{} response.
type lcStore struct {
	Finalized struct {
		Slot               string `json:"slot"`
		BeaconRoot         string `json:"beacon_root"`
		ExecutionBlockHash string `json:"execution_block_hash"`
	} `json:"finalized"`
	CurrentRoot string  `json:"current_sync_committee_root"`
	NextRoot    *string `json:"next_sync_committee_root"`
	Period      string  `json:"period"`
}

// executionBlock is the eth-light-client ExecutionBlock{} response.
type executionBlock struct {
	BlockNumber uint64 `json:"block_number"`
	BlockHash   string `json:"block_hash"`
	StateRoot   string `json:"state_root"`
}

func smartQuery[T any](ctx context.Context, neu *cosmos.Client, contract string, q any) (T, error) {
	var out T
	msg, err := json.Marshal(q)
	if err != nil {
		return out, err
	}
	raw, err := neu.SmartQuery(ctx, contract, msg)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("decode %s response: %w", contract, err)
	}
	return out, nil
}

// notFound reports a contract query that failed because the item does not exist.
func notFound(err error) bool {
	var q *cosmos.QueryError
	return errors.As(err, &q) && (strings.Contains(q.Log, "not proven") || strings.Contains(q.Log, "not found") ||
		strings.Contains(q.Log, "no execution") || strings.Contains(q.Log, "no finalized"))
}

// toNeutron executes Sepolia → Neutron messages against the newest execution block the
// eth-light-client has proven (SPEC §5.4).
func (e *Executor) toNeutron(ctx context.Context) error {
	msgs, err := pendingMessages(ctx, e.st, store.Sepolia)
	if err != nil || len(msgs) == 0 {
		return err
	}
	lc := e.dep.Neutron.Contracts.EthLightClient
	s, err := smartQuery[lcStore](ctx, e.neu, lc, map[string]any{"store": struct{}{}})
	if err != nil {
		return err
	}
	hdr, err := e.sender.Client().HeaderByHash(ctx, common.HexToHash(s.Finalized.ExecutionBlockHash))
	if err != nil {
		return fmt.Errorf("finalized execution block: %w", err)
	}
	n := hdr.Number.Uint64()
	blk, err := smartQuery[executionBlock](ctx, e.neu, lc, map[string]any{"execution_block": map[string]any{"block_number": n}})
	if notFound(err) {
		return nil // the eth-updater proves it
	}
	if err != nil {
		return err
	}
	now := time.Now()
	for _, p := range msgs {
		if p.SentBlock > n || !e.retries.ready(p.ID, now) {
			continue
		}
		if err := e.executeOnNeutron(ctx, p, n, common.HexToHash(blk.StateRoot)); err != nil {
			d := e.retries.failed(p.ID, now)
			slog.Warn("message execution failed; backing off", "id", common.Hash(p.ID), "to", "neutron", "retry_in", d, "err", err)
		}
	}
	return nil
}

func (e *Executor) executeOnNeutron(ctx context.Context, p store.PendingMessage, n uint64, stateRoot common.Hash) error {
	inbox := e.dep.Neutron.Contracts.Inbox
	id := hex.EncodeToString(p.ID[:])
	done, err := smartQuery[bool](ctx, e.neu, inbox, map[string]any{"executed": map[string]string{"id": id}})
	if err != nil {
		return err
	}
	if done {
		e.retries.done(p.ID)
		return nil
	}
	msg, err := e.message(p, e.dep.Sepolia.Domain, e.dep.Neutron.Domain)
	if err != nil {
		return err
	}
	proof, err := ethereum.ProveSlot(ctx, e.sender.Client().RPC(), e.dep.Sepolia.Contracts.Outbox, contracts.CommitmentSlot(p.ID), n, stateRoot)
	if err != nil {
		return err
	}
	if proof.Value.Cmp(common.Big1) != 0 {
		return fmt.Errorf("outbox commitment is %s at block %d, expected 1", proof.Value, n)
	}
	exec := map[string]any{"execute": map[string]any{
		"message": neutronMessage{
			Version: msg.Version, SrcDomain: hex.EncodeToString(msg.SrcDomain[:]), SrcApp: hex.EncodeToString(msg.SrcApp[:]),
			Nonce: strconv.FormatUint(msg.Nonce, 10), DstDomain: hex.EncodeToString(msg.DstDomain[:]),
			DstApp: hex.EncodeToString(msg.DstApp[:]), Payload: hex.EncodeToString(msg.Payload),
		},
		"block_number":  n,
		"account_proof": hexList(proof.AccountProof),
		"storage_proof": hexList(proof.StorageProof),
	}}
	body, err := json.Marshal(exec)
	if err != nil {
		return err
	}
	tx, err := e.signer.Execute(ctx, inbox, body)
	if err != nil {
		if strings.Contains(err.Error(), "already executed") {
			e.retries.done(p.ID)
			return nil
		}
		return err
	}
	e.retries.done(p.ID)
	e.m.actions.WithLabelValues(e.Name(), "execute_on_neutron").Inc()
	slog.Info("message executed", "id", common.Hash(p.ID), "to", "neutron", "block", n, "tx", fmt.Sprintf("%X", tx.Hash), "height", tx.Height)
	return nil
}

func hexList[T ~[]byte](bs []T) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = hex.EncodeToString(b)
	}
	return out
}
