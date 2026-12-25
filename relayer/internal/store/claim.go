package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	claimRetry   = 2 * time.Second  // between attempts while another process holds an account
	claimCheck   = 30 * time.Second // between checks that the claim's connection is alive
	claimTimeout = 10 * time.Second // for one round trip
	// How long a lost claim may stay with someone else. The database may still count our own
	// dead connection as the holder, so the first refusals prove nothing.
	claimGrace = 5 * time.Minute
)

// ErrClaimLost means another process took over an account this one was using.
var ErrClaimLost = errors.New("another process uses this account")

// Claim is the exclusive right to send from a set of accounts, among the processes that share
// a database. Two processes with one key would send conflicting transactions, which happens
// whenever a platform starts the new version before it stops the old one. It is a session
// advisory lock on a connection of its own, so the database frees it when the process dies.
type Claim struct {
	db       *pgx.ConnConfig
	accounts []string
	conn     *pgx.Conn // nil after the connection was lost
	held     bool
}

// NewClaim waits until no other process holds any of the accounts, or ctx ends.
func NewClaim(ctx context.Context, pool *pgxpool.Pool, accounts ...string) (*Claim, error) {
	c := &Claim{db: pool.Config().ConnConfig, accounts: append([]string(nil), accounts...)}
	sort.Strings(c.accounts)
	for waiting := false; ; {
		ok, err := c.try(ctx)
		switch {
		case ok:
			return c, nil
		case ctx.Err() != nil:
			c.Close()
			return nil, ctx.Err()
		case err != nil:
			slog.Warn("cannot claim the accounts yet", "err", err)
		case !waiting:
			waiting = true
			slog.Info("waiting for another process to stop using these accounts", "accounts", c.accounts)
		}
		if !sleep(ctx, claimRetry) {
			c.Close()
			return nil, ctx.Err()
		}
	}
}

// Keep watches the claim until ctx ends. A lost connection is replaced; it fails only when
// another process holds an account and keeps it. Close the claim once nothing sends any more.
func (c *Claim) Keep(ctx context.Context) error { return c.keep(ctx, claimCheck, claimGrace) }

func (c *Claim) keep(ctx context.Context, check, grace time.Duration) error {
	var refused time.Time // since when another process has held an account
	for sleep(ctx, check) {
		if c.alive(ctx) {
			continue
		}
		ok, err := c.try(ctx)
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			slog.Warn("claim lost with its connection; trying again", "err", err)
		case ok:
			refused = time.Time{}
			slog.Info("claim taken again after a lost connection")
		case refused.IsZero():
			refused = time.Now()
		case time.Since(refused) >= grace:
			return fmt.Errorf("%w: %v", ErrClaimLost, c.accounts)
		}
	}
	return nil
}

func (c *Claim) alive(ctx context.Context) bool {
	if !c.held {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, claimTimeout)
	defer cancel()
	if c.conn.Ping(ctx) == nil {
		return true
	}
	c.Close()
	return false
}

// try takes every account or none.
func (c *Claim) try(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, claimTimeout)
	defer cancel()
	if c.conn == nil {
		conn, err := pgx.ConnectConfig(ctx, c.db)
		if err != nil {
			return false, mapErr("connect for the claim", err)
		}
		c.conn = conn
	}
	for _, a := range c.accounts {
		var ok bool
		if err := c.conn.QueryRow(ctx, "select pg_try_advisory_lock(hashtextextended($1, 0))", "tessera account "+a).Scan(&ok); err != nil {
			c.Close()
			return false, mapErr("claim an account", err)
		}
		if !ok {
			if _, err := c.conn.Exec(ctx, "select pg_advisory_unlock_all()"); err != nil {
				c.Close()
				return false, mapErr("release a partial claim", err)
			}
			return false, nil
		}
	}
	c.held = true
	return true, nil
}

// Close gives the accounts up.
func (c *Claim) Close() {
	c.held = false
	if c.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), claimTimeout)
	defer cancel()
	if err := c.conn.Close(ctx); err != nil {
		slog.Debug("close the claim's connection", "err", err)
	}
	c.conn = nil
}

// sleep reports whether d passed before ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
