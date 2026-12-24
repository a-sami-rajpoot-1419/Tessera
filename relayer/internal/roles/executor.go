package roles

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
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
	policy  Policy
	reserve reserve
	refused map[[32]byte]string // messages this executor leaves alone, and why
}

// Policy is what an operator is willing to deliver.
type Policy struct {
	// MinFee is the smallest fee worth delivering for, in tUSDC base units. Messages of apps
	// that pay none count as 0. nil accepts all.
	MinFee *big.Int
	// Watches says that the Sepolia key also pays for a watcher's challenges.
	Watches bool
}

// NewExecutor builds an executor for one deployment.
func NewExecutor(dep *deployments.Deployment, st *store.Store, m *Metrics, sender *evm.Sender, neu *cosmos.Client, signer *cosmwasm.Signer, policy Policy) (*Executor, error) {
	outbox, err := dep.Neutron.Contract(dep.Neutron.Contracts.Outbox)
	if err != nil {
		return nil, err
	}
	return &Executor{
		dep: dep, st: st, m: m, sender: sender, neu: neu, signer: signer, outbox: outbox,
		lc:      newTMClient(sender.Client(), dep.Sepolia.Contracts.TendermintLightClient),
		inbox:   contracts.MustABI(contracts.Inbox),
		retries: newBackoff(), policy: policy, reserve: reserve{keep: policy.Watches}, refused: map[[32]byte]string{},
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

// maxRetries bounds the messages that failed before and are tried again in one step, so that
// a pile of them cannot hold up the messages behind it.
const maxRetries = 10

// route is one direction as the chains stand at this step.
type route struct {
	upTo     uint64                                            // messages sent up to this block can be proven
	app      store.Hash                                        // the tUSDC app on the destination
	capacity *big.Int                                          // the most that app moves in one hour, so in one message
	execute  func(context.Context, store.PendingMessage) error // proves and executes one
}

// deliver executes the messages src has sent since block start that open's route can prove.
// open is asked only when a message waits, and returns nil when none can be delivered now.
func (e *Executor) deliver(ctx context.Context, src store.Chain, start uint64, to string, open func(context.Context) (*route, error)) error {
	var r *route
	retries := maxRetries
	now := time.Now()
	return eachPending(ctx, e.st, src, start, func(page []store.PendingMessage) (bool, error) {
		if r == nil {
			var err error
			if r, err = open(ctx); err != nil || r == nil {
				return false, err
			}
		}
		for _, p := range page {
			if p.SentBlock > r.upTo {
				return false, nil // this one and all behind it wait for a newer header
			}
			if !e.retries.ready(p.ID, now) || e.refuse(p, r, to) {
				continue
			}
			if e.retries.tried(p.ID) {
				if retries == 0 {
					continue
				}
				retries--
			}
			if err := r.execute(ctx, p); err != nil {
				if ctx.Err() != nil {
					return false, ctx.Err()
				}
				d := e.retries.failed(p.ID, now)
				slog.Warn("message execution failed; backing off", "id", common.Hash(p.ID), "to", to, "retry_in", d, "err", err)
			}
		}
		return true, nil
	})
}

// refuse reports whether to leave a message alone, and says why once. It costs no RPC call,
// and is asked again every step: the owner of the destination app can raise its limit.
func (e *Executor) refuse(p store.PendingMessage, r *route, to string) bool {
	why := refusal(p, r.app, r.capacity, e.policy.MinFee)
	if why == "" {
		delete(e.refused, p.ID)
		return false
	}
	if e.refused[p.ID] != why {
		e.refused[p.ID] = why
		e.m.alerts.WithLabelValues(e.Name(), why).Inc()
		slog.Warn("message left alone", "id", common.Hash(p.ID), "to", to, "reason", why)
	}
	return true
}

// Reasons to leave a message alone; also the names of their alerts.
const (
	aboveCapacity = "above_capacity" // the destination app would refuse it at any time (SPEC §8.3)
	feeTooLow     = "fee_too_low"
)

func refusal(p store.PendingMessage, app store.Hash, capacity, minFee *big.Int) string {
	if p.DstApp == app {
		if t, err := indexer.DecodeTransfer(p.Payload); err == nil && t.Amount.Cmp(capacity) > 0 {
			return aboveCapacity
		}
	}
	fee := p.Fee
	if fee == nil {
		fee = new(big.Int)
	}
	if minFee != nil && fee.Cmp(minFee) < 0 {
		return feeTooLow
	}
	return ""
}

// toSepolia executes Neutron → Sepolia messages against the light client's newest
// finalized height (SPEC §5.3): the outbox commitment is proven at height h-1 against the
// app hash in header h.
func (e *Executor) toSepolia(ctx context.Context) error {
	return e.deliver(ctx, store.Neutron, e.dep.Neutron.StartHeight, "sepolia", e.routeToSepolia)
}

func (e *Executor) routeToSepolia(ctx context.Context) (*route, error) {
	// A frozen client refuses every proof. Waiting here, rather than failing each message,
	// keeps their retries from backing off, so delivery resumes as soon as it is recovered.
	if frozen, err := e.lc.frozen(ctx); err != nil {
		return nil, err
	} else if frozen {
		e.m.alerts.WithLabelValues(e.Name(), "client_frozen").Inc()
		return nil, nil
	}
	h, err := e.lc.latestHeight(ctx)
	if err != nil {
		return nil, err
	}
	cs, err := e.lc.consensusState(ctx, h)
	if err != nil {
		return nil, err
	}
	if cs.TimestampNs == 0 {
		return nil, nil // read from a node that has not seen this height yet
	}
	vault := e.dep.Sepolia.Contracts.BridgeVault
	out, err := e.sender.Client().Call(ctx, vault, contracts.MustABI(contracts.BridgeVault), "rateLimitCapacity")
	if err != nil {
		return nil, err
	}
	capacity, err := contracts.Convert[*big.Int](out[0])
	if err != nil {
		return nil, fmt.Errorf("BridgeVault.rateLimitCapacity: %w", err)
	}
	return &route{upTo: h - 1, app: store.Hash(common.BytesToHash(vault.Bytes())), capacity: capacity,
		execute: func(ctx context.Context, p store.PendingMessage) error { return e.executeOnSepolia(ctx, p, h, cs) }}, nil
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
	if ok, err := e.reserve.spare(ctx, e.Name(), e.sender, e.m); err != nil || !ok {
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

// notProven reports a query for execution block n that failed because the light client holds
// no proof of it. A contract's error reaches a client only as text.
func notProven(err error, n uint64) bool {
	var q *cosmos.QueryError
	return errors.As(err, &q) && strings.Contains(q.Log, fmt.Sprintf("execution block %d is not proven", n))
}

// toNeutron executes Sepolia → Neutron messages against the newest execution block the
// eth-light-client has proven (SPEC §5.4).
func (e *Executor) toNeutron(ctx context.Context) error {
	return e.deliver(ctx, store.Sepolia, e.dep.Sepolia.StartBlock, "neutron", e.routeToNeutron)
}

func (e *Executor) routeToNeutron(ctx context.Context) (*route, error) {
	lc := e.dep.Neutron.Contracts.EthLightClient
	s, err := smartQuery[lcStore](ctx, e.neu, lc, map[string]any{"store": struct{}{}})
	if err != nil {
		return nil, err
	}
	hdr, err := e.sender.Client().HeaderByHash(ctx, common.HexToHash(s.Finalized.ExecutionBlockHash))
	if err != nil {
		return nil, fmt.Errorf("finalized execution block: %w", err)
	}
	n := hdr.Number.Uint64()
	blk, err := smartQuery[executionBlock](ctx, e.neu, lc, map[string]any{"execution_block": map[string]any{"block_number": n}})
	if notProven(err, n) {
		return nil, nil // the eth-updater proves it
	}
	if err != nil {
		return nil, err
	}
	mint := e.dep.Neutron.Contracts.BridgeMint
	app, err := e.dep.Neutron.Contract(mint)
	if err != nil {
		return nil, err
	}
	cfg, err := smartQuery[struct {
		Capacity string `json:"rate_limit_capacity"`
	}](ctx, e.neu, mint, map[string]any{"config": struct{}{}})
	if err != nil {
		return nil, err
	}
	capacity, ok := new(big.Int).SetString(cfg.Capacity, 10)
	if !ok {
		return nil, fmt.Errorf("bridge-mint rate limit %q is not a number", cfg.Capacity)
	}
	root := common.HexToHash(blk.StateRoot)
	return &route{upTo: n, app: store.Hash(common.BytesToHash(app)), capacity: capacity,
		execute: func(ctx context.Context, p store.PendingMessage) error { return e.executeOnNeutron(ctx, p, n, root) }}, nil
}

// executedOnNeutron reads whether the Neutron inbox has executed the message.
func (e *Executor) executedOnNeutron(ctx context.Context, id [32]byte) (bool, error) {
	return smartQuery[bool](ctx, e.neu, e.dep.Neutron.Contracts.Inbox, map[string]any{"executed": map[string]string{"id": hex.EncodeToString(id[:])}})
}

func (e *Executor) executeOnNeutron(ctx context.Context, p store.PendingMessage, n uint64, stateRoot common.Hash) error {
	inbox := e.dep.Neutron.Contracts.Inbox
	done, err := e.executedOnNeutron(ctx, p.ID)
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
		if err := lostRace(err, func() (bool, error) { return e.executedOnNeutron(ctx, p.ID) }); err != nil {
			return err
		}
		e.retries.done(p.ID)
		slog.Info("message already executed by another executor", "id", common.Hash(p.ID), "to", "neutron")
		return nil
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
