package store

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAttackDemoQueue(t *testing.T) {
	env, s := relayerStore(t)
	ctx := context.Background()
	web := env.open(t, "tessera_web")
	attacker := acct(20, 0xad)

	request := func() (string, *time.Time) {
		var outcome string
		var next *time.Time
		require.NoError(t, web.QueryRow(ctx, "select * from tessera_web_api.request_attack()").Scan(&outcome, &next))
		return outcome, next
	}
	type state struct {
		Online, Ready    bool
		Address          *string
		NextAt           *time.Time
		Cooldown, PerDay int
		RequestedAt      *time.Time
		Stage, PendingID *string
		Height           *int64
		Tx               *string
	}
	read := func() (v state) {
		require.NoError(t, web.QueryRow(ctx, "select * from tessera_web_api.attack_state()").Scan(&v.Online, &v.Ready,
			&v.Address, &v.NextAt, &v.Cooldown, &v.PerDay, &v.RequestedAt, &v.Stage, &v.PendingID, &v.Height, &v.Tx))
		return v
	}
	poll := func(ready bool) (int64, bool) {
		id, ok, err := s.PollAttack(ctx, attacker, ready)
		require.NoError(t, err)
		return id, ok
	}
	age := func(d string) { // moves every request into the past
		_, err := env.Super.Exec(ctx, `update tessera.attack_requests set requested_at = requested_at - $1::interval,
			claimed_at = claimed_at - $1::interval`, d)
		require.NoError(t, err)
	}

	got := read()
	require.False(t, got.Online)
	require.Nil(t, got.Stage)
	outcome, _ := request()
	require.Equal(t, "offline", outcome, "no service has ever reported")

	_, ok := poll(false)
	require.False(t, ok)
	outcome, _ = request()
	require.Equal(t, "unfunded", outcome)

	_, ok = poll(true)
	require.False(t, ok, "nothing is waiting")
	outcome, next := request()
	require.Equal(t, "queued", outcome)
	got = read()
	require.Equal(t, "queued", *got.Stage)
	require.True(t, got.Online && got.Ready)
	require.Equal(t, "0x"+hexOf(h(0))[24:62]+"ad", *got.Address)
	require.WithinDuration(t, got.RequestedAt.Add(time.Duration(got.Cooldown)*time.Second), *next, time.Second)
	outcome, next = request()
	require.Equal(t, "cooldown", outcome)
	require.NotNil(t, next)

	_, ok = poll(false)
	require.False(t, ok, "a service that cannot pay claims nothing")
	id, ok := poll(true)
	require.True(t, ok)
	_, ok = poll(true)
	require.False(t, ok, "a claimed request is handed out once")
	require.Equal(t, "forging", *read().Stage)

	require.NoError(t, s.FinishAttack(ctx, id, &ForgedHeader{PendingID: h(1), Height: 77, Tx: h(2)}))
	got = read()
	require.Equal(t, "submitted", *got.Stage)
	require.Equal(t, "0x"+hexOf(h(1)), *got.PendingID)
	require.Equal(t, int64(77), *got.Height)
	require.Equal(t, "0x"+hexOf(h(2)), *got.Tx)
	require.ErrorIs(t, s.FinishAttack(ctx, id, nil), ErrInvalidTransition, "an outcome is recorded once")

	// A failed attempt does not use up the day, but the cooldown still holds.
	age("10 minutes")
	outcome, _ = request()
	require.Equal(t, "queued", outcome)
	id, ok = poll(true)
	require.True(t, ok)
	require.NoError(t, s.FinishAttack(ctx, id, nil))
	require.Equal(t, "failed", *read().Stage)
	outcome, _ = request()
	require.Equal(t, "cooldown", outcome)

	// Unclaimed requests go stale instead of running long after the visitor left.
	age("10 minutes")
	outcome, _ = request()
	require.Equal(t, "queued", outcome)
	age("5 minutes 1 second")
	_, ok = poll(true)
	require.False(t, ok)
	require.Equal(t, "failed", *read().Stage)

	// The day's limit counts everything that may have cost a bond.
	for i := 2; i < got.PerDay; i++ {
		age("10 minutes")
		outcome, _ = request()
		require.Equal(t, "queued", outcome, i)
	}
	age("10 minutes")
	outcome, next = request()
	require.Equal(t, "cooldown", outcome, "the day's limit")
	require.True(t, next.After(time.Now().Add(20*time.Hour)))
	age("1 day")
	outcome, _ = request()
	require.Equal(t, "queued", outcome)

	// A service that stopped reporting.
	_, err := env.Super.Exec(ctx, "update tessera.attacker set seen_at = seen_at - interval '61 seconds'")
	require.NoError(t, err)
	require.False(t, read().Online)
	outcome, _ = request()
	require.Equal(t, "offline", outcome)
}

func TestSimultaneousAttackRequestsGetOneSlot(t *testing.T) {
	env, s := relayerStore(t)
	ctx := context.Background()
	web := env.open(t, "tessera_web")
	_, _, err := s.PollAttack(ctx, acct(20, 0xad), true)
	require.NoError(t, err)

	const visitors = 8
	outcomes := make([]string, visitors)
	errs := make([]error, visitors)
	var wg sync.WaitGroup
	for i := range visitors {
		wg.Go(func() {
			var next *time.Time
			errs[i] = web.QueryRow(ctx, "select * from tessera_web_api.request_attack()").Scan(&outcomes[i], &next)
		})
	}
	wg.Wait()
	queued := 0
	for i := range visitors {
		require.NoError(t, errs[i])
		if outcomes[i] == "queued" {
			queued++
		}
	}
	require.Equal(t, 1, queued, outcomes)
}
