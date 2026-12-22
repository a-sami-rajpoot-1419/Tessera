package store

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// The website's server reaches the database as tessera_web (0005_web.sql).

func TestRateLimitCountsPerKeyAndWindow(t *testing.T) {
	env, _ := relayerStore(t)
	ctx := context.Background()
	web := env.open(t, "tessera_web")
	key := make([]byte, 32)
	key[0] = 7
	hit := func(k []byte) (bool, int) {
		var allowed bool
		var remaining int
		var reset time.Time
		require.NoError(t, web.QueryRow(ctx, "select * from tessera_web_api.rate_limit_hit($1, 3600, 3)", k).
			Scan(&allowed, &remaining, &reset))
		require.True(t, reset.After(time.Now()))
		return allowed, remaining
	}
	for want := 2; want >= 0; want-- {
		ok, rem := hit(key)
		require.True(t, ok)
		require.Equal(t, want, rem)
	}
	ok, rem := hit(key)
	require.False(t, ok, "the fourth hit in the window is refused")
	require.Zero(t, rem)

	other := make([]byte, 32)
	other[0] = 8
	ok, _ = hit(other)
	require.True(t, ok, "keys are counted separately")

	// A new window starts the count again.
	_, err := env.Super.Exec(ctx, "update tessera.rate_limits set window_start = window_start - interval '2 hours' where key = $1", key)
	require.NoError(t, err)
	ok, rem = hit(key)
	require.True(t, ok)
	require.Equal(t, 2, rem)

	for _, bad := range []string{
		"select * from tessera_web_api.rate_limit_hit($1, 0, 3)",
		"select * from tessera_web_api.rate_limit_hit($1, 60, 0)",
		"select * from tessera_web_api.rate_limit_hit($1, 3601, 3)",
	} {
		err := pgx.BeginFunc(ctx, web, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, bad, key); return err })
		require.Equal(t, "TS007", pgCode(err), bad)
	}
	err = pgx.BeginFunc(ctx, web, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "select * from tessera_web_api.rate_limit_hit($1, 60, 3)", []byte{1})
		return err
	})
	require.Equal(t, "23514", pgCode(err), "a key must be a 32-byte hash")
}

func TestRelayerReportsRefuseReplaysAndClockSkew(t *testing.T) {
	env, _ := relayerStore(t)
	ctx := context.Background()
	web := env.open(t, "tessera_web")
	addr := acct(20, 9)
	report := func(issued time.Time) error {
		_, err := web.Exec(ctx, `select tessera_web_api.record_relayer_report($1, $2, 'operator-c',
			array['watcher', 'indexer'], 'v0.2.0', 10, 20, $3)`, addr, acct(20, 3), issued)
		return err
	}
	now := time.Now()
	require.NoError(t, report(now.Add(-time.Minute)))
	require.Equal(t, "TS006", pgCode(report(now.Add(-time.Minute))), "the same report again is a replay")
	require.Equal(t, "TS006", pgCode(report(now.Add(-2*time.Minute))), "an older report is a replay")
	require.Equal(t, "TS005", pgCode(report(now.Add(10*time.Minute))), "too far ahead")
	require.Equal(t, "TS005", pgCode(report(now.Add(-10*time.Minute))), "too old")
	require.NoError(t, report(now))

	var operator string
	var roles []string
	var sepolia, neutron int64
	require.NoError(t, web.QueryRow(ctx, `select operator, roles, sepolia_block, neutron_height
		from public.relayer_reports where evm_address = $1`, "0x"+hexOf(h(0))[24:62]+"09").
		Scan(&operator, &roles, &sepolia, &neutron))
	require.Equal(t, "operator-c", operator)
	require.Equal(t, []string{"watcher", "indexer"}, roles)
	require.Equal(t, int64(10), sepolia)
	require.Equal(t, int64(20), neutron)

	_, err := web.Exec(ctx, `select tessera_web_api.record_relayer_report($1, null, 'operator-c',
		array['minter'], 'v0.2.0', null, null, now())`, acct(20, 10))
	require.Equal(t, "23514", pgCode(err), "unknown roles are refused")
}

func TestWebRoleReadsViewsAndWritesOnlyThroughItsAPI(t *testing.T) {
	env, s := relayerStore(t)
	ctx := context.Background()
	_, err := s.RecordMessageSent(ctx, sent(1, Sepolia, Neutron, 100))
	require.NoError(t, err)
	require.NoError(t, s.AdvanceCursor(ctx, Sepolia, "events", 5))
	web := env.open(t, "tessera_web")

	var n int
	for _, q := range []string{
		"select count(*) from public.messages", "select count(*) from public.tm_headers",
		"select count(*) from public.bond_events", "select count(*) from public.relayers",
		"select count(*) from public.relayer_reports",
	} {
		require.NoError(t, web.QueryRow(ctx, q).Scan(&n), q)
	}
	var block int64
	require.NoError(t, web.QueryRow(ctx, "select block from public.indexer_cursors where chain = 'sepolia'").Scan(&block))
	require.Equal(t, int64(5), block)

	for _, q := range []string{
		"update tessera.messages set fee = 0",
		"insert into tessera.relayer_reports (evm_address, operator, roles, version, issued_at) values ('\\x01', 'x', array['watcher'], 'v', now())",
		"delete from tessera.rate_limits",
		"select * from tessera.rate_limits",
		"select * from tessera_admin.migrations",
		"select tessera_api.get_cursor('sepolia', 'events')",
		"select tessera_api.heartbeat('x', null, null, array['watcher'], 'v', now())",
		"call tessera_admin.seal_web_api()",
		"create table public.x (a int)",
	} {
		require.Equal(t, insufficientPrivilege, pgCode(denied(ctx, web, q)), q)
	}
	for _, role := range []string{"anon", "tessera_relayer"} {
		p := env.open(t, role)
		for _, q := range []string{
			"select * from tessera_web_api.rate_limit_hit('\\x00', 60, 1)",
			"select * from public.indexer_cursors",
			"select * from tessera.rate_limits",
		} {
			require.Equal(t, insufficientPrivilege, pgCode(denied(ctx, p, q)), "%s: %s", role, q)
		}
	}
}

func TestAccountTransfersMatchThePublicView(t *testing.T) {
	env, s := relayerStore(t)
	ctx := context.Background()
	for i := byte(1); i <= 3; i++ {
		m := sent(i, Sepolia, Neutron, 100+uint64(i))
		m.BlockTime = t0.Add(time.Duration(i) * time.Minute)
		if i == 3 {
			m.Transfer.Sender = acct(20, 0x55)
			m.Transfer.Recipient = acct(32, 0x66)
		}
		_, err := s.RecordMessageSent(ctx, m)
		require.NoError(t, err)
	}
	_, err := s.RecordMessageExecuted(ctx, MessageExecuted{ID: h(2), Chain: Neutron, Tx: h(0xef), Block: 900,
		BlockTime: t0.Add(10 * time.Minute), Executor: acct(20, 0x77)})
	require.NoError(t, err)
	web := env.open(t, "tessera_web")

	sender := "0x" + hexOf(h(0))[24:62] + "01"
	rows, err := web.Query(ctx, "select id, stage from public.account_transfers($1, 10)", sender)
	require.NoError(t, err)
	type row struct{ ID, Stage string }
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	require.NoError(t, err)
	require.Equal(t, []row{{"0x" + hexOf(h(2)), "executed"}, {"0x" + hexOf(h(1)), "sent"}}, got, "newest first, only this account")

	// Every column equals the view's.
	var same bool
	require.NoError(t, web.QueryRow(ctx, `select (select array_agg(t order by t.id) from public.account_transfers($1, 10) t)
		= (select array_agg(v order by v.id) from public.messages v where v.sender = $1)`, sender).Scan(&same))
	require.True(t, same)

	// The payload is published, so a visitor can rebuild the message and execute it.
	var payload string
	require.NoError(t, web.QueryRow(ctx, "select payload from public.account_transfers($1, 10) where id = $2",
		sender, "0x"+hexOf(h(2))).Scan(&payload))
	var stored []byte
	require.NoError(t, env.Super.QueryRow(ctx, "select payload from tessera.messages where id = decode($1, 'hex')", hexOf(h(2))).Scan(&stored))
	require.NotEmpty(t, stored)
	require.Equal(t, "0x"+hex.EncodeToString(stored), payload)

	recipient := "0x" + hexOf(h(0x66))
	require.NoError(t, web.QueryRow(ctx, "select count(*) from public.account_transfers($1, 10)", recipient).Scan(new(int)))
	var n int
	require.NoError(t, web.QueryRow(ctx, "select count(*) from public.account_transfers($1, 10)", recipient).Scan(&n))
	require.Equal(t, 1, n, "a 32-byte recipient matches too")
	require.NoError(t, web.QueryRow(ctx, "select count(*) from public.account_transfers('not-hex', 10)").Scan(&n))
	require.Zero(t, n, "malformed input matches nothing")

	var activity int
	require.NoError(t, web.QueryRow(ctx, "select count(*) from public.relayer_activity($1, null, 10)",
		"0x"+hexOf(h(0))[24:62]+"77").Scan(&activity))
	require.Equal(t, 1, activity, "the execution is the executor's activity")
}
