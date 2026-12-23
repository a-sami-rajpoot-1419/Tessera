package roles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"time"

	"github.com/cometbft/cometbft/types"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/tendermint"
)

// Watcher checks every header anyone submits to TendermintLightClient and challenges a
// forged one inside the challenge window (SPEC §6.4). It needs nothing but Sepolia and a
// Neutron RPC: submissions are read from SubmissionPublished logs, which every RPC
// serves, and every Ed25519 signature is verified the way the contract would.
//
// It also compares the states the client finalizes with Neutron's own blocks. A difference
// means a forged header outlived its window (SPEC §2, one honest watcher) or validators
// equivocated; no challenge can undo that, so it alerts for the guardian to freeze the client.
type Watcher struct {
	lc     *tmClient
	sender *evm.Sender
	neu    *cosmos.Client
	m      *Metrics
	window time.Duration

	cursor  uint64                    // next block to scan; 0 until the first step
	queue   map[common.Hash][]byte    // published submissions not yet settled
	checked map[common.Hash]time.Time // pending IDs settled, kept until after their deadline

	finalized map[uint64]bool // heights of finalized states to compare with Neutron; true once reported wrong
}

// SubmissionPublished(bytes32 indexed pendingId, bytes submission) and
// HeaderFinalized(bytes32 indexed pendingId, uint64 indexed height, bytes32 appHash).
var (
	submissionPublished = contracts.MustABI(contracts.TendermintLightClient).Events["SubmissionPublished"]
	headerFinalized     = contracts.MustABI(contracts.TendermintLightClient).Events["HeaderFinalized"]
)

const (
	// reorgDepth re-scans the newest blocks each step; a log re-seen is skipped by ID.
	reorgDepth = 8
	// maxScan bounds one eth_getLogs range (free RPC tiers refuse large ones).
	maxScan = 500
)

// NewWatcher reads the challenge window once; it is immutable.
func NewWatcher(ctx context.Context, lcAddr common.Address, sender *evm.Sender, neu *cosmos.Client, m *Metrics) (*Watcher, error) {
	lc := newTMClient(sender.Client(), lcAddr)
	window, err := lc.seconds(ctx, "challengeWindow")
	if err != nil {
		return nil, err
	}
	return &Watcher{
		lc: lc, sender: sender, neu: neu, m: m, window: window,
		queue: map[common.Hash][]byte{}, checked: map[common.Hash]time.Time{}, finalized: map[uint64]bool{},
	}, nil
}

// Name implements Role.
func (*Watcher) Name() string { return "watcher" }

// Step implements Role.
func (w *Watcher) Step(ctx context.Context) error {
	sep := w.sender.Client()
	head, err := sep.LatestBlock(ctx)
	if err != nil {
		return err
	}
	if w.cursor == 0 {
		// The newest state may have been finalized while no watcher was running.
		latest, err := w.lc.latestHeight(ctx)
		if err != nil {
			return err
		}
		w.finalized[latest] = false
		// Look back one window: a block is at least a second, so W seconds span at most
		// W blocks, and any header submitted earlier is past its deadline.
		back := uint64(w.window/time.Second) + reorgDepth
		w.cursor = 1
		if head > back {
			w.cursor = head - back
		}
	}
	for from := w.cursor; from <= head; from += maxScan {
		to := min(from+maxScan-1, head)
		logs, err := sep.FilterLogs(ctx, ethereum.FilterQuery{
			FromBlock: new(big.Int).SetUint64(from), ToBlock: new(big.Int).SetUint64(to),
			Addresses: []common.Address{w.lc.addr}, Topics: [][]common.Hash{{submissionPublished.ID, headerFinalized.ID}},
		})
		if err != nil {
			return err
		}
		for _, l := range logs {
			if l.Removed {
				continue
			}
			if len(l.Topics) == 3 && l.Topics[0] == headerFinalized.ID {
				if h := l.Topics[2].Big().Uint64(); !w.finalized[h] {
					w.finalized[h] = false
				}
				continue
			}
			if len(l.Topics) != 2 {
				continue
			}
			id := l.Topics[1]
			if _, done := w.checked[id]; done {
				continue
			}
			data, err := publishedSubmission(l.Data)
			if err != nil {
				w.m.alerts.WithLabelValues(w.Name(), "undecodable_log").Inc()
				slog.Error("undecodable SubmissionPublished log", "pending_id", id, "tx", l.TxHash, "err", err)
				continue
			}
			w.queue[id] = data
		}
	}
	w.cursor = max(w.cursor, head+1-min(head, reorgDepth))

	// Every queued submission is checked on its own: one that cannot be settled now
	// (an RPC error) is retried next step without delaying the others.
	var errs []error
	for id, data := range w.queue {
		done, err := w.check(ctx, id, data)
		if done {
			delete(w.queue, id)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	for h := range w.finalized {
		if err := w.checkFinalized(ctx, h); err != nil {
			errs = append(errs, err)
		}
	}
	now := time.Now()
	for id, until := range w.checked {
		if now.After(until.Add(time.Hour)) {
			delete(w.checked, id)
		}
	}
	return errors.Join(errs...)
}

// publishedSubmission unpacks the event's data, abi.encode(bytes), to the submission.
func publishedSubmission(data []byte) ([]byte, error) {
	vals, err := submissionPublished.Inputs.NonIndexed().Unpack(data)
	if err != nil {
		return nil, err
	}
	b, ok := vals[0].([]byte)
	if !ok || len(vals) != 1 {
		return nil, errors.New("unexpected SubmissionPublished data")
	}
	return b, nil
}

// check verifies one published submission and challenges it if any signature is invalid.
// done is false only when the outcome is still open (a read or send to retry).
func (w *Watcher) check(ctx context.Context, id common.Hash, data []byte) (done bool, err error) {
	p, err := w.lc.pendingHeader(ctx, id)
	if err != nil {
		return false, err
	}
	if p.Submitter == (common.Address{}) {
		w.checked[id] = time.Now() // finalized or rejected already
		return true, nil
	}
	deadline := time.Unix(int64(p.Deadline), 0) // #nosec G115 -- block timestamps fit
	settle := func(err error) (bool, error) {
		w.checked[id] = deadline
		return true, err
	}
	if crypto.Keccak256Hash(data) != p.SubmissionHash {
		// The contract emits the exact preimage, so the RPC served a wrong log.
		w.m.alerts.WithLabelValues(w.Name(), "submission_mismatch").Inc()
		return false, fmt.Errorf("pending %s: published submission does not hash to the stored one", id)
	}
	trusted, sub, err := contracts.DecodeSubmission(data)
	if err != nil {
		return settle(fmt.Errorf("pending %s: %w", id, err))
	}
	bad, err := tendermint.InvalidSignatures(sub)
	if err != nil {
		return settle(fmt.Errorf("pending %s: %w", id, err))
	}
	log := slog.With("pending_id", id, "height", p.Height, "submitter", p.Submitter)
	if len(bad) == 0 {
		log.Info("header verified", "signatures", len(sub.Commit.Signatures))
		w.compareWithNeutron(ctx, log, sub)
		return settle(nil)
	}
	log.Warn("forged header: invalid signature", "index", bad[0], "invalid", len(bad))
	rcpt, err := w.sender.Send(ctx, w.lc.addr, w.lc.abi, nil, "challengeSignature", [32]byte(id), trusted, sub, big.NewInt(int64(bad[0])))
	switch {
	case err == nil:
		w.m.actions.WithLabelValues(w.Name(), "challenge").Inc()
		log.Info("forged header challenged and rejected", "index", bad[0], "tx", rcpt.TxHash)
		return settle(nil)
	case contracts.IsRevert(err, "UnknownPending"):
		log.Info("forged header already rejected by another watcher")
		return settle(nil)
	case contracts.IsRevert(err, "ChallengeWindowClosed"):
		w.m.alerts.WithLabelValues(w.Name(), "challenge_missed").Inc()
		return settle(fmt.Errorf("pending %s: forged header outlived its challenge window", id))
	case contracts.IsRevert(err, "SignatureValid"):
		// The contract and CometBFT disagree on a signature: a verifier bug, never expected.
		w.m.alerts.WithLabelValues(w.Name(), "verifier_disagreement").Inc()
		return settle(fmt.Errorf("pending %s: the contract holds signature %d valid, CometBFT does not", id, bad[0]))
	default:
		// Two watchers estimating in the same block both pass; the second one's
		// transaction then reverts on-chain. The header being resolved settles it.
		if p, perr := w.lc.pendingHeader(ctx, id); perr == nil && p.Submitter == (common.Address{}) {
			log.Info("forged header already rejected by another watcher")
			return settle(nil)
		}
		return false, fmt.Errorf("challenge %s: %w", id, err)
	}
}

// checkFinalized compares the client's finalized state at height with Neutron's block. A
// wrong state stays on the list, and alerts every step, until a recovery drops it.
func (w *Watcher) checkFinalized(ctx context.Context, height uint64) error {
	cs, err := w.lc.consensusState(ctx, height)
	if err != nil {
		return err
	}
	if cs.TimestampNs == 0 {
		delete(w.finalized, height) // a recovery dropped it
		return nil
	}
	head, err := w.neu.LatestHeight(ctx)
	if err != nil {
		return err
	}
	sh, err := w.neu.SignedHeader(ctx, int64(min(height, head))) // #nosec G115 -- heights fit
	if err != nil {
		return err
	}
	matches, known := sameState(cs, height, sh.Header)
	if !known {
		return fmt.Errorf("finalized height %d: this Neutron RPC is behind, at %d", height, head)
	}
	if matches {
		delete(w.finalized, height)
		return nil
	}
	w.m.alerts.WithLabelValues(w.Name(), "state_mismatch").Inc()
	if !w.finalized[height] {
		w.finalized[height] = true
		slog.Error("the light client finalized a state Neutron never had: freeze it now with the guardian key, then recover it",
			"height", height, "client_app_hash", common.Hash(cs.AppHash), "neutron_height", head)
	}
	return nil
}

// sameState reports whether cs, finalized at height, is the state of Neutron's header h. h is
// the block at height or, when Neutron has none there yet, its newest block: a state no newer
// than that block cannot be one Neutron is still to produce. known is false when only a
// Neutron node that is further along can tell.
func sameState(cs contracts.ConsensusState, height uint64, h *types.Header) (matches, known bool) {
	if uint64(h.Height) != height { // #nosec G115 -- heights are positive
		return false, !stateTime(cs).After(h.Time)
	}
	return bytes.Equal(cs.AppHash[:], h.AppHash) && bytes.Equal(cs.ValidatorsHash[:], h.ValidatorsHash) &&
		bytes.Equal(cs.NextValidatorsHash[:], h.NextValidatorsHash) && stateTime(cs).Equal(h.Time), true
}

// compareWithNeutron flags a header whose signatures are all valid but which is not the
// block Neutron committed: only validators signing two blocks at one height (equivocation)
// produce that, and it is evidence for Neutron, outside what a challenge can prove.
func (w *Watcher) compareWithNeutron(ctx context.Context, log *slog.Logger, sub contracts.HeaderSubmission) {
	sh, err := w.neu.SignedHeader(ctx, int64(sub.Header.Height)) // #nosec G115 -- heights fit
	if err != nil {
		log.Warn("cannot compare the header with Neutron", "err", err)
		return
	}
	if !bytes.Equal(sh.Hash(), sub.Commit.BlockHash[:]) {
		w.m.alerts.WithLabelValues(w.Name(), "equivocation").Inc()
		log.Error("validly signed header differs from Neutron's block: validators equivocated",
			"neutron_hash", common.BytesToHash(sh.Hash()), "submitted_hash", common.Hash(sub.Commit.BlockHash))
	}
}
