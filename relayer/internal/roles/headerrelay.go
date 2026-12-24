package roles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/store"
	"github.com/tessera-bridge/tessera/internal/tendermint"
)

// HeaderRelay keeps TendermintLightClient on Sepolia far enough ahead of Neutron for the
// messages waiting to execute, and fresh enough not to expire (SPEC §6). It submits only
// headers it verified itself, so its bond is never at risk, and it finalizes every
// pending header whose window has closed, its own or anyone's.
type HeaderRelay struct {
	lc       *tmClient
	bonds    *bondReader
	sender   *evm.Sender
	neu      *cosmos.Client
	st       *store.Store
	m        *Metrics
	trusting time.Duration
	window   time.Duration
	start    uint64 // the deployment's first Neutron height
	reserve  reserve
	unseen   int // steps in a row without the newest trusted state

	// inflight covers the index's lag: heights this process submitted, until the indexer
	// lists them as pending (or they finalize).
	inflight map[uint64]time.Time
	// own are the headers this process submitted, read from the submit receipt, so it
	// finalizes them as soon as the window closes. The index lists a header only once
	// Sepolia has finalized its block, which can be longer than the window itself.
	// Memory only: after a restart the index finds them, later but just as surely.
	own map[[32]byte]ownHeader
	// resolved are headers this process finalized or found resolved that the lagging index
	// may still list as pending; kept until it stops listing them, so they are not retried.
	resolved map[[32]byte]bool
}

type ownHeader struct {
	height   uint64
	deadline time.Time
}

var headerSubmitted = contracts.MustABI(contracts.TendermintLightClient).Events["HeaderSubmitted"]

// unseenLimit is how many steps may pass without the newest trusted state before it is an error.
const unseenLimit = 10

// maxBisections bounds the search for a header the trusted validators can vouch for.
const maxBisections = 16

// NewHeaderRelay reads the light client's parameters once; they are immutable. watches says
// that the sender's key also pays for a watcher's challenges.
func NewHeaderRelay(ctx context.Context, dep *deployments.Deployment, sender *evm.Sender, neu *cosmos.Client, st *store.Store, m *Metrics, watches bool) (*HeaderRelay, error) {
	lc := newTMClient(sender.Client(), dep.Sepolia.Contracts.TendermintLightClient)
	trusting, err := lc.seconds(ctx, "trustingPeriod")
	if err != nil {
		return nil, err
	}
	window, err := lc.seconds(ctx, "challengeWindow")
	if err != nil {
		return nil, err
	}
	bondsAddr, err := lc.bonds(ctx)
	if err != nil {
		return nil, err
	}
	return &HeaderRelay{
		lc: lc, bonds: &bondReader{sep: sender.Client(), addr: bondsAddr, abi: contracts.MustABI(contracts.BondManager)},
		sender: sender, neu: neu, st: st, m: m, trusting: trusting, window: window,
		start: dep.Neutron.StartHeight, reserve: reserve{keep: watches},
		inflight: map[uint64]time.Time{}, own: map[[32]byte]ownHeader{}, resolved: map[[32]byte]bool{},
	}, nil
}

// Name implements Role.
func (*HeaderRelay) Name() string { return "header-relay" }

// Step implements Role.
func (r *HeaderRelay) Step(ctx context.Context) error {
	if frozen, err := r.lc.frozen(ctx); err != nil {
		return err
	} else if frozen {
		r.m.alerts.WithLabelValues(r.Name(), "client_frozen").Inc()
		// A recovery drops every header in flight, so none of them covers a height any more.
		clear(r.inflight)
		return errors.New("light client is frozen, by conflicting headers or by its guardian: owner recovery is required")
	}
	pending, err := pendingHeaders(ctx, r.st)
	if err != nil {
		return err
	}
	now, err := r.sender.Client().LatestTime(ctx)
	if err != nil {
		return err
	}
	// A header that cannot be finalized keeps no other, and no message, waiting.
	return errors.Join(r.finalize(ctx, pending, now), r.advance(ctx, pending, now))
}

// advance submits a header when a message or the trusting period needs one.
func (r *HeaderRelay) advance(ctx context.Context, pending []store.PendingHeader, now time.Time) error {
	latest, err := r.lc.latestHeight(ctx)
	if err != nil {
		return err
	}
	trusted, err := r.lc.consensusState(ctx, latest)
	if err != nil {
		return err
	}
	if trusted.TimestampNs == 0 {
		// Two reads of a public endpoint can reach two nodes: the second has not seen the
		// block that finalized this height. An empty state is no reason for a recovery.
		if r.unseen++; r.unseen >= unseenLimit {
			return fmt.Errorf("the state at the latest height %d has been empty for %d steps", latest, r.unseen)
		}
		return nil
	}
	r.unseen = 0
	if age := now.Sub(stateTime(trusted)); age >= r.trusting {
		r.m.alerts.WithLabelValues(r.Name(), "trust_expired").Inc()
		return fmt.Errorf("the latest trusted state (height %d) is %s old, past the %s trusting period: owner recovery is required",
			latest, age.Round(time.Second), r.trusting)
	}
	var newest uint64 // block of the newest message waiting
	if err := eachPending(ctx, r.st, store.Neutron, r.start, func(page []store.PendingMessage) (bool, error) {
		newest = page[len(page)-1].SentBlock
		return true, nil
	}); err != nil {
		return err
	}
	for h, at := range r.inflight {
		if h <= latest || now.Sub(at) > r.window+10*time.Minute {
			delete(r.inflight, h)
		}
	}
	need := neededHeight(latest, stateTime(trusted), now, r.trusting, newest, r.covered(pending))
	if need == 0 {
		return nil
	}
	// Keeping the client from expiring comes before the reserve; serving messages does not.
	if !refreshDue(stateTime(trusted), now, r.trusting) {
		if ok, err := r.reserve.spare(ctx, r.Name(), r.sender, r.m); err != nil || !ok {
			return err
		}
	}
	return r.submit(ctx, latest, trusted, need)
}

// covered is the highest height a header from this relayer is on its way to finalizing.
func (r *HeaderRelay) covered(pending []store.PendingHeader) uint64 {
	var c uint64
	for _, p := range pending {
		// Another submitter's header may be a forgery that will be rejected; waiting on it
		// would hand an attacker a window of delay, so only our own count.
		if bytes.Equal(p.Submitter, r.sender.Address().Bytes()) {
			c = max(c, p.Height)
		}
	}
	for h := range r.inflight {
		c = max(c, h)
	}
	return c
}

// neededHeight is the lowest height the light client must reach, or 0 when it is far
// enough: every waiting Neutron→Sepolia message sent at block S needs a finalized header
// above S (its proof is against the app hash in header S+1), and a trusted state older
// than half the trusting period is refreshed before it can expire. newest is the block of the
// newest waiting message, 0 when none waits.
func neededHeight(latest uint64, trustedAt, now time.Time, trusting time.Duration, newest, covered uint64) uint64 {
	var need uint64
	if newest != 0 && newest+1 > latest {
		need = newest + 1
	}
	if refreshDue(trustedAt, now, trusting) {
		need = max(need, latest+1)
	}
	if need == 0 || covered >= need {
		return 0
	}
	return need
}

func refreshDue(trustedAt, now time.Time, trusting time.Duration) bool {
	return now.Sub(trustedAt) > trusting/2
}

// finalize resolves every header whose window has closed by Sepolia's clock: those this
// process submitted, straight from memory, and every other one the index lists.
func (r *HeaderRelay) finalize(ctx context.Context, pending []store.PendingHeader, now time.Time) error {
	due := map[[32]byte]uint64{}
	for id, h := range r.own {
		if !now.Before(h.deadline) {
			due[id] = h.height
		}
	}
	listed := map[[32]byte]bool{}
	for _, p := range pending {
		id := [32]byte(p.PendingID)
		listed[id] = true
		if !now.Before(p.Deadline) && !r.resolved[id] {
			due[id] = p.Height
		}
	}
	for id := range r.resolved {
		if !listed[id] {
			delete(r.resolved, id)
		}
	}
	var errs []error
	for id, height := range due {
		_, err := r.sender.Send(ctx, r.lc.addr, r.lc.abi, nil, "finalize", id)
		switch {
		case err == nil:
			r.m.actions.WithLabelValues(r.Name(), "finalize").Inc()
			slog.Info("header finalized", "pending_id", common.Hash(id), "height", height)
			delete(r.own, id)
			r.resolved[id] = true
		case contracts.IsRevert(err, "UnknownPending"):
			// Resolved already: finalized by someone else, or rejected by a challenge.
			delete(r.own, id)
			r.resolved[id] = true
		case contracts.IsRevert(err, "ChallengeWindowOpen"):
			// Sepolia's clock is behind the block time we read; retried next step.
		default:
			errs = append(errs, fmt.Errorf("finalize %s: %w", common.Hash(id), err))
		}
	}
	return errors.Join(errs...)
}

// submittedHeader reads the pending ID and deadline of the light client's HeaderSubmitted
// event from a submitHeader receipt.
func submittedHeader(lc common.Address, logs []*types.Log) ([32]byte, ownHeader, error) {
	for _, l := range logs {
		if l.Address != lc || len(l.Topics) != 4 || l.Topics[0] != headerSubmitted.ID {
			continue
		}
		vals, err := headerSubmitted.Inputs.NonIndexed().Unpack(l.Data)
		if err != nil {
			return [32]byte{}, ownHeader{}, fmt.Errorf("decode HeaderSubmitted: %w", err)
		}
		deadline, ok := vals[len(vals)-1].(uint64)
		if !ok {
			return [32]byte{}, ownHeader{}, errors.New("decode HeaderSubmitted: deadline is not a uint64")
		}
		return l.Topics[1], ownHeader{
			height:   l.Topics[2].Big().Uint64(),
			deadline: time.Unix(int64(deadline), 0), // #nosec G115 -- a block timestamp
		}, nil
	}
	return [32]byte{}, ownHeader{}, errors.New("submitHeader receipt has no HeaderSubmitted event")
}

// submit relays the newest Neutron header the trusted validators can vouch for, which is
// at least need. Headers between trusted and target are skipped (SPEC §6.2 check 7).
func (r *HeaderRelay) submit(ctx context.Context, latest uint64, trusted contracts.ConsensusState, need uint64) error {
	head, err := r.neu.LatestHeight(ctx)
	if err != nil {
		return err
	}
	if head < need {
		return nil // Neutron has not produced the block yet
	}
	trustedNext, err := r.neu.ValidatorSet(ctx, int64(latest)+1) // #nosec G115 -- heights fit
	if err != nil {
		return err
	}
	target := head
	var sub contracts.HeaderSubmission
	for i := 0; ; i++ {
		sh, err := r.neu.SignedHeader(ctx, int64(target)) // #nosec G115
		if err != nil {
			return err
		}
		vals, err := r.neu.ValidatorSet(ctx, int64(target)) // #nosec G115
		if err != nil {
			return err
		}
		verr := tendermint.Verify(int64(latest), trusted.NextValidatorsHash[:], sh, vals, trustedNext) // #nosec G115
		if verr == nil {
			if sub, err = tendermint.Build(int64(latest), sh, vals, trustedNext); err != nil { // #nosec G115
				return err
			}
			break
		}
		// Too little of the trusted set signed: try a header closer to the trusted one.
		if i == maxBisections || target == latest+1 || target-(target-latest)/2 < need {
			return fmt.Errorf("no verifiable header between %d and %d: %w", need, target, verr)
		}
		target -= (target - latest) / 2
	}
	if err := r.checkBond(ctx); err != nil {
		return err
	}
	rcpt, err := r.sender.Send(ctx, r.lc.addr, r.lc.abi, nil, "submitHeader", latest, sub)
	if err != nil {
		return fmt.Errorf("submit header %d: %w", target, err)
	}
	r.inflight[target] = time.Now()
	if id, h, err := submittedHeader(r.lc.addr, rcpt.Logs); err != nil {
		// The header is on chain; the index will list it for finalizing, only later.
		slog.Warn("submitted header not tracked for prompt finalizing", "height", target, "tx", rcpt.TxHash, "err", err)
	} else {
		r.own[id] = h
	}
	r.m.actions.WithLabelValues(r.Name(), "submit_header").Inc()
	slog.Info("header submitted", "height", target, "trusted_height", latest, "tx", rcpt.TxHash, "gas", rcpt.GasUsed)
	return nil
}

// checkBond refuses to submit without a free bond, with a message the operator can act on.
func (r *HeaderRelay) checkBond(ctx context.Context) error {
	avail, err := r.bonds.value(ctx, "available", r.sender.Address())
	if err != nil {
		return err
	}
	minBond, err := r.bonds.value(ctx, "minBond")
	if err != nil {
		return err
	}
	if avail.Cmp(minBond) < 0 {
		r.m.alerts.WithLabelValues(r.Name(), "bond_insufficient").Inc()
		return fmt.Errorf("free bond of %s is %s wei, below the %s wei a header locks: run `tessera bond deposit`",
			r.sender.Address(), avail, minBond)
	}
	return nil
}
