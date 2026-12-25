package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"time"

	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/store"
)

const (
	// The website calls the service offline a minute after its last poll.
	pollEvery = 4 * time.Second
	// How often the bond is read again, and topped up when an attack has used it.
	bondEvery = 30 * time.Second
	// Long enough for a transaction to be mined on a slow day.
	attackTimeout = 4 * time.Minute
)

// queue is the part of the database the service uses.
type queue interface {
	PollAttack(ctx context.Context, attacker []byte, ready bool) (int64, bool, error)
	FinishAttack(ctx context.Context, id int64, h *store.ForgedHeader) error
}

// demo runs the attacks visitors ask for. The database decides whether and when one may run;
// the service only reports that it is alive and holds a bond to lose.
type demo struct {
	q         queue
	address   []byte
	forge     func(context.Context) (*store.ForgedHeader, error)
	bond      func(context.Context) (bool, error)
	now       func() time.Time
	ready     bool
	checkBond time.Time
}

func (a *attacker) serveRequests(ctx context.Context) error {
	url, err := env("TESSERA_DATABASE_URL")
	if err != nil {
		return err
	}
	pool, err := store.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	st, err := store.New(ctx, pool)
	if err != nil {
		return err
	}
	// During an update two copies overlap, and both would top up the bond.
	claim, err := store.NewClaim(ctx, pool, a.sender.Address().Hex())
	if err != nil {
		return nil //nolint:nilerr // interrupted while waiting
	}
	ctx, stop := context.WithCancelCause(ctx)
	kept := make(chan struct{})
	go func() { defer close(kept); stop(claim.Keep(ctx)) }()
	defer func() { stop(nil); <-kept; claim.Close() }()
	d := &demo{
		q: st, address: a.sender.Address().Bytes(), now: time.Now, bond: a.ensureBond,
		// The header is always the chain's own: with every watcher down it would finalize a
		// true state, so a visitor can never harm the bridge.
		forge: func(ctx context.Context) (*store.ForgedHeader, error) { return a.forge(ctx, forgery{}) },
	}
	slog.Info("waiting for attack requests", "adversary", a.sender.Address())
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for {
		if err := d.step(ctx); err != nil && ctx.Err() == nil {
			slog.Error("attack service", "err", err)
		}
		select {
		case <-ctx.Done():
			if err := context.Cause(ctx); errors.Is(err, store.ErrClaimLost) {
				return err
			}
			return nil
		case <-tick.C:
		}
	}
}

// step polls once and runs the claimed attack, if any.
func (d *demo) step(ctx context.Context) error {
	if now := d.now(); !now.Before(d.checkBond) {
		d.checkBond = now.Add(bondEvery)
		ok, err := d.bond(ctx)
		if err != nil {
			slog.Warn("no bond to lose", "err", err)
		}
		d.ready = ok && err == nil
	}
	id, claimed, err := d.q.PollAttack(ctx, d.address, d.ready)
	if err != nil || !claimed {
		return err
	}
	actx, cancel := context.WithTimeout(ctx, attackTimeout)
	defer cancel()
	h, forgeErr := d.forge(actx)
	// The bond is gone, or in doubt: read it again before offering another attack.
	d.ready, d.checkBond = false, d.now().Add(bondEvery)
	if forgeErr != nil {
		slog.Error("attack not submitted", "request", id, "err", forgeErr)
		h = nil
	}
	// Recorded even while shutting down, so the visitor sees what happened.
	fctx, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	return d.q.FinishAttack(fctx, id, h)
}

// ensureBond reports whether an unlocked minimum bond is in place, depositing one if not.
func (a *attacker) ensureBond(ctx context.Context) (bool, error) {
	bm := contracts.MustABI(contracts.BondManager)
	read := func(method string, args ...any) (*big.Int, error) {
		out, err := a.sep.Call(ctx, a.bonds, bm, method, args...)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		return contracts.Convert[*big.Int](out[0])
	}
	minBond, err := read("minBond")
	if err != nil {
		return false, err
	}
	have, err := read("available", a.sender.Address())
	if err != nil {
		return false, err
	}
	if have.Cmp(minBond) >= 0 {
		return true, nil
	}
	ctx, cancel := context.WithTimeout(ctx, attackTimeout)
	defer cancel()
	if _, err := a.sender.Send(ctx, a.bonds, bm, minBond, "deposit"); err != nil {
		return false, fmt.Errorf("deposit a bond: %w", err)
	}
	return true, nil
}
