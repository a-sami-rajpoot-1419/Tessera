package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const quick = 20 * time.Millisecond

func TestClaimWaitsForTheOtherProcess(t *testing.T) {
	env, _ := relayerStore(t)
	ctx := context.Background()
	pool := env.open(t, "tessera_relayer")

	old, err := NewClaim(ctx, pool, "0xA", "fetch1a")
	require.NoError(t, err)
	other, err := NewClaim(ctx, pool, "0xB") // another operator is not held up
	require.NoError(t, err)
	defer other.Close()

	// One shared account is enough to wait, and waiting must not hold the other one.
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, err = NewClaim(short, pool, "0xC", "fetch1a")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	free, err := NewClaim(ctx, pool, "0xC")
	require.NoError(t, err)
	free.Close()

	got := make(chan error, 1)
	go func() {
		c, err := NewClaim(ctx, pool, "0xA", "fetch1a")
		if err == nil {
			c.Close()
		}
		got <- err
	}()
	select {
	case <-got:
		t.Fatal("claimed while another process held the accounts")
	case <-time.After(300 * time.Millisecond):
	}
	old.Close()
	select {
	case err := <-got:
		require.NoError(t, err)
	case <-time.After(3 * claimRetry):
		t.Fatal("the released accounts were never claimed")
	}
}

// drop ends the claim's connection from the server's side.
func drop(t *testing.T, env *testEnv, c *Claim) {
	t.Helper()
	_, err := env.Super.Exec(context.Background(), "select pg_terminate_backend($1)", c.conn.PgConn().PID())
	require.NoError(t, err)
}

func TestClaimIsTakenAgainAfterALostConnection(t *testing.T) {
	env, _ := relayerStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool := env.open(t, "tessera_relayer")
	c, err := NewClaim(ctx, pool, "0xA")
	require.NoError(t, err)
	drop(t, env, c)

	done := make(chan error, 1)
	go func() { done <- c.keep(ctx, quick, time.Minute) }()
	held := func() bool {
		var n int
		require.NoError(t, env.Super.QueryRow(ctx, `select count(*) from pg_locks where locktype = 'advisory'
			and database = (select oid from pg_database where datname = current_database())`).Scan(&n))
		return n == 1
	}
	require.Eventually(t, held, 5*time.Second, quick)
	cancel()
	require.NoError(t, <-done)
}

func TestClaimLostToAnotherProcessIsFatal(t *testing.T) {
	env, _ := relayerStore(t)
	ctx := context.Background()
	pool := env.open(t, "tessera_relayer")
	c, err := NewClaim(ctx, pool, "0xA")
	require.NoError(t, err)
	drop(t, env, c)
	thief, err := NewClaim(ctx, pool, "0xA")
	require.NoError(t, err)
	defer thief.Close()

	short, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	require.ErrorIs(t, c.keep(short, quick, 200*time.Millisecond), ErrClaimLost)
}
