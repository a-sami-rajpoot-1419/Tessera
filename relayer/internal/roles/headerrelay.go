package roles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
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

	// inflight covers the index's lag: heights this process submitted, until the indexer
	// lists them as pending (or they finalize).
	inflight map[uint64]time.Time
}

// maxBisections bounds the search for a header the trusted validators can vouch for.
const maxBisections = 16

// NewHeaderRelay reads the light client's parameters once; they are immutable.
func NewHeaderRelay(ctx context.Context, lcAddr common.Address, sender *evm.Sender, neu *cosmos.Client, st *store.Store, m *Metrics) (*HeaderRelay, error) {
	lc := newTMClient(sender.Client(), lcAddr)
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
		inflight: map[uint64]time.Time{},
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
		return errors.New("light client is frozen: misbehaviour was proven; owner recovery is required")
	}
	pending, err := pendingHeaders(ctx, r.st)
	if err != nil {
		return err
	}
	now, err := r.sender.Client().LatestTime(ctx)
	if err != nil {
		return err
	}
	if err := r.finalize(ctx, pending, now); err != nil {
		return err
	}

	latest, err := r.lc.latestHeight(ctx)
	if err != nil {
		return err
	}
	trusted, err := r.lc.consensusState(ctx, latest)
	if err != nil {
		return err
	}
	if age := now.Sub(stateTime(trusted)); age >= r.trusting {
		r.m.alerts.WithLabelValues(r.Name(), "trust_expired").Inc()
		return fmt.Errorf("the latest trusted state (height %d) is %s old, past the %s trusting period: owner recovery is required",
			latest, age.Round(time.Second), r.trusting)
	}
	msgs, err := pendingMessages(ctx, r.st, store.Neutron)
	if err != nil {
		return err
	}
	for h, at := range r.inflight {
		if h <= latest || now.Sub(at) > r.window+10*time.Minute {
			delete(r.inflight, h)
		}
	}
	need := neededHeight(latest, stateTime(trusted), now, r.trusting, msgs, r.covered(pending))
	if need == 0 {
		return nil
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
// than half the trusting period is refreshed before it can expire.
func neededHeight(latest uint64, trustedAt, now time.Time, trusting time.Duration, msgs []store.PendingMessage, covered uint64) uint64 {
	var need uint64
	for _, m := range msgs {
		if m.SentBlock+1 > latest {
			need = max(need, m.SentBlock+1)
		}
	}
	if now.Sub(trustedAt) > trusting/2 {
		need = max(need, latest+1)
	}
	if need == 0 || covered >= need {
		return 0
	}
	return need
}

func (r *HeaderRelay) finalize(ctx context.Context, pending []store.PendingHeader, now time.Time) error {
	for _, p := range pending {
		if now.Before(p.Deadline) {
			continue
		}
		_, err := r.sender.Send(ctx, r.lc.addr, r.lc.abi, nil, "finalize", [32]byte(p.PendingID))
		switch {
		case err == nil:
			r.m.actions.WithLabelValues(r.Name(), "finalize").Inc()
			slog.Info("header finalized", "pending_id", common.Hash(p.PendingID), "height", p.Height)
		case contracts.IsRevert(err, "UnknownPending"), contracts.IsRevert(err, "ChallengeWindowOpen"):
			// Resolved already (the index lags), or Sepolia's clock is behind ours.
		default:
			return fmt.Errorf("finalize %s: %w", common.Hash(p.PendingID), err)
		}
	}
	return nil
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
