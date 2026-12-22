package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// testDB creates an empty database on the server named by TESSERA_TEST_DATABASE_URL
// (a superuser URL for a disposable local Postgres) and drops it when the test ends.
// The Supabase API roles are created if the server lacks them, as on a plain Postgres.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	admin := os.Getenv("TESSERA_TEST_DATABASE_URL")
	if admin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("TESSERA_TEST_DATABASE_URL must be set in CI; the database tests may not be skipped there")
		}
		t.Skip("TESSERA_TEST_DATABASE_URL not set (make test-db starts a local Postgres)")
	}
	ctx := context.Background()
	root, err := pgx.Connect(ctx, admin)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close(ctx) })

	for _, r := range []string{"anon", "authenticated"} {
		var exists bool
		require.NoError(t, root.QueryRow(ctx, "select exists (select 1 from pg_roles where rolname = $1)", r).Scan(&exists))
		if !exists {
			_, err := root.Exec(ctx, "create role "+pgx.Identifier{r}.Sanitize()+" nologin") // nosemgrep: go.lang.security.audit.sqli.pgx-sqli.pgx-sqli -- DDL takes no bind parameters; the identifier is quoted by pgx.Identifier
			require.NoError(t, err)
		}
	}
	buf := make([]byte, 6)
	_, err = rand.Read(buf)
	require.NoError(t, err)
	name := "tessera_test_" + hex.EncodeToString(buf)
	_, err = root.Exec(ctx, "create database "+pgx.Identifier{name}.Sanitize()) // nosemgrep: go.lang.security.audit.sqli.pgx-sqli.pgx-sqli -- DDL takes no bind parameters; the identifier is quoted by pgx.Identifier
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := root.Exec(ctx, "drop database "+pgx.Identifier{name}.Sanitize()+" with (force)") // nosemgrep: go.lang.security.audit.sqli.pgx-sqli.pgx-sqli -- DDL takes no bind parameters; the identifier is quoted by pgx.Identifier
		require.NoError(t, err)
	})

	u, err := url.Parse(admin)
	require.NoError(t, err)
	u.Path = "/" + name
	pool, err := Open(ctx, u.String())
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	// Supabase's defaults: the API roles get every privilege on new public tables,
	// so the migration's revokes are what keep them read-only.
	_, err = pool.Exec(ctx, `grant usage on schema public to anon, authenticated;
		alter default privileges in schema public grant all on tables to anon, authenticated`)
	require.NoError(t, err)
	return pool
}

// as runs fn in a transaction with the given role, then rolls it back.
func as(t *testing.T, pool *pgxpool.Pool, role string, fn func(tx pgx.Tx) error) error {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "set local role "+pgx.Identifier{role}.Sanitize())
	require.NoError(t, err)
	return fn(tx)
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

const (
	insufficientPrivilege = "42501"
	checkViolation        = "23514"
)

var (
	id1 = make([]byte, 32)
	app = make([]byte, 32)
)

func init() {
	id1[31] = 1
	app[31] = 0xaa
}

func insertMessage(tx pgx.Tx, id []byte, src string, block int64, payload []byte) error {
	if payload == nil {
		payload = []byte{}
	}
	dst := "neutron"
	if src == "neutron" {
		dst = "sepolia"
	}
	_, err := tx.Exec(context.Background(), `insert into messages
		(id, src_chain, dst_chain, src_app, dst_app, nonce, payload, sent_tx, sent_block, sent_block_time)
		values ($1, $2, $3, $4, $4, 1, $5, '0xabc', $6, '2026-12-22T00:00:00Z')`,
		id, src, dst, app, payload, block)
	return err
}

func TestMigrateIsIdempotentAndDetectsEdits(t *testing.T) {
	pool := testDB(t)
	ctx := context.Background()

	applied, err := Migrate(ctx, pool)
	require.NoError(t, err)
	all, err := Migrations()
	require.NoError(t, err)
	require.Len(t, applied, len(all))

	again, err := Migrate(ctx, pool)
	require.NoError(t, err)
	require.Empty(t, again, "a second run applies nothing")

	_, err = pool.Exec(ctx, "update tessera_admin.migrations set checksum = 'x' where version = $1", all[0].Version)
	require.NoError(t, err)
	_, err = Migrate(ctx, pool)
	require.ErrorIs(t, err, ErrChecksumMismatch)

	_, err = pool.Exec(ctx, "update tessera_admin.migrations set checksum = $1 where version = $2", all[0].Checksum, all[0].Version)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "insert into tessera_admin.migrations (version, checksum) values ('9999_future', 'x')")
	require.NoError(t, err)
	_, err = Migrate(ctx, pool)
	require.ErrorContains(t, err, "9999_future")
}

func TestConcurrentMigrationsApplyOnce(t *testing.T) {
	pool := testDB(t)
	var wg sync.WaitGroup
	results := make([][]string, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = Migrate(context.Background(), pool)
		}()
	}
	wg.Wait()
	total := 0
	for i := range results {
		require.NoError(t, errs[i])
		total += len(results[i])
	}
	all, err := Migrations()
	require.NoError(t, err)
	require.Equal(t, len(all), total, "each migration applied exactly once")
}

func TestWebsiteRolesOnlyRead(t *testing.T) {
	pool := testDB(t)
	ctx := context.Background()
	_, err := Migrate(ctx, pool)
	require.NoError(t, err)
	require.NoError(t, as(t, pool, "tessera_relayer", func(tx pgx.Tx) error {
		return insertMessage(tx, id1, "sepolia", 10, nil)
	}))
	// as() rolls back; insert for real so reads have something to see.
	_, err = pool.Exec(ctx, `insert into messages (id, src_chain, dst_chain, src_app, dst_app, nonce,
		payload, sent_tx, sent_block, sent_block_time) values ($1, 'sepolia', 'neutron', $2, $2, 1, '', '0x1', 10, now())`, id1, app)
	require.NoError(t, err)

	for _, role := range []string{"anon", "authenticated"} {
		var n int
		require.NoError(t, as(t, pool, role, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "select count(*) from message_status").Scan(&n)
		}), role)
		require.Equal(t, 1, n, role)

		writes := []string{
			"update messages set fee = 0",
			"delete from messages",
			"truncate messages",
			"insert into relayers values ('x', null, null, '{}', 'v', now(), now())",
			"select * from cursors",
			"select * from tessera_admin.migrations",
		}
		for _, q := range writes {
			err := as(t, pool, role, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, q); return err })
			require.Error(t, err, "%s: %s", role, q)
			require.Equal(t, insufficientPrivilege, pgCode(err), "%s: %s: %v", role, q, err)
		}
		err := as(t, pool, role, func(tx pgx.Tx) error { return insertMessage(tx, id1, "sepolia", 1, nil) })
		require.Equal(t, insufficientPrivilege, pgCode(err), role)
	}
}

func TestRelayerRoleHasNoDDLOrDelete(t *testing.T) {
	pool := testDB(t)
	ctx := context.Background()
	_, err := Migrate(ctx, pool)
	require.NoError(t, err)
	for _, q := range []string{
		"create table x (a int)",
		"drop table messages",
		"alter table messages add column x int",
		"delete from messages",
		"truncate messages",
		"select * from tessera_admin.migrations",
	} {
		err := as(t, pool, "tessera_relayer", func(tx pgx.Tx) error { _, err := tx.Exec(ctx, q); return err })
		require.Error(t, err, q)
		require.Contains(t, []string{insufficientPrivilege, "42P01"}, pgCode(err), "%s: %v", q, err)
	}
}

func TestConstraintsRejectInconsistentRows(t *testing.T) {
	pool := testDB(t)
	ctx := context.Background()
	_, err := Migrate(ctx, pool)
	require.NoError(t, err)

	bad := map[string]func(tx pgx.Tx) error{
		"payload over 1024 bytes": func(tx pgx.Tx) error {
			return insertMessage(tx, id1, "sepolia", 1, make([]byte, 1025))
		},
		"same source and destination": func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `insert into messages (id, src_chain, dst_chain, src_app, dst_app, nonce,
				payload, sent_tx, sent_block, sent_block_time) values ($1, 'sepolia', 'sepolia', $2, $2, 1, '', 'x', 1, now())`, id1, app)
			return err
		},
		"short message id": func(tx pgx.Tx) error { return insertMessage(tx, id1[:31], "sepolia", 1, nil) },
		"half-recorded execution": func(tx pgx.Tx) error {
			if err := insertMessage(tx, id1, "sepolia", 1, nil); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "update messages set executed_tx = 'x'")
			return err
		},
		"amount of 2^256": func(tx pgx.Tx) error {
			if err := insertMessage(tx, id1, "sepolia", 1, nil); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "update messages set amount = 2::numeric ^ 256")
			return err
		},
		"rejected header without challenger": func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `insert into tm_headers (pending_id, height, trusted_height, submitter,
				header_hash, app_hash, deadline, status, submitted_tx, submitted_block, submitted_block_time,
				resolved_tx, resolved_block, resolved_block_time)
				values ($1, 2, 1, 'x', $1, $1, now(), 'rejected', 'x', 1, now(), 'y', 2, now())`, id1)
			return err
		},
		"slash without challenger": func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `insert into bond_events (tx_hash, log_index, block, block_time, relayer, kind, amount)
				values ('x', 0, 1, now(), 'r', 'slashed', 1)`)
			return err
		},
		"bad operator name": func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "insert into relayers values ('Bad Name', null, null, '{}', 'v', now(), now())")
			return err
		},
	}
	for name, fn := range bad {
		err := as(t, pool, "tessera_relayer", fn)
		require.Error(t, err, name)
		require.Contains(t, []string{checkViolation, "23502"}, pgCode(err), "%s: %v", name, err)
	}
}

func TestMessageStageComesFromChainData(t *testing.T) {
	pool := testDB(t)
	ctx := context.Background()
	_, err := Migrate(ctx, pool)
	require.NoError(t, err)

	id2 := make([]byte, 32)
	id2[31] = 2
	stage := func(id []byte) string {
		var s string
		require.NoError(t, pool.QueryRow(ctx, "select stage from message_status where id = $1", id).Scan(&s))
		return s
	}
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }() // no-op after Commit; releases the connection on failure
	require.NoError(t, insertMessage(tx, id1, "sepolia", 100, nil))
	require.NoError(t, insertMessage(tx, id2, "neutron", 50, nil))
	require.NoError(t, tx.Commit(ctx))
	require.Equal(t, "sent", stage(id1))
	require.Equal(t, "sent", stage(id2))

	// Sepolia → Neutron: provable once an execution block at or after it is proven.
	_, err = pool.Exec(ctx, `insert into eth_execution_headers values (99, $1, 'x', 1, now(), now())`, id1)
	require.NoError(t, err)
	require.Equal(t, "sent", stage(id1))
	_, err = pool.Exec(ctx, `insert into eth_execution_headers values (100, $1, 'x', 1, now(), now())`, id1)
	require.NoError(t, err)
	require.Equal(t, "provable", stage(id1))

	// Neutron → Sepolia: provable once a header above the send height is finalized (SPEC §6.7).
	insertHeader := func(pid byte, height int, status string) {
		p := make([]byte, 32)
		p[0] = pid
		var resolved any
		if status != "pending" {
			resolved = "y"
		}
		_, err := pool.Exec(ctx, `insert into tm_headers (pending_id, height, trusted_height, submitter,
			header_hash, app_hash, deadline, status, submitted_tx, submitted_block, submitted_block_time, resolved_tx)
			values ($1, $2, 1, 'x', $1, $1, now(), $3, 'x', 1, now(), $4)`, p, height, status, resolved)
		require.NoError(t, err)
	}
	insertHeader(1, 50, "finalized")
	insertHeader(2, 51, "pending")
	require.Equal(t, "sent", stage(id2), "a header at the send height, or a pending one, does not prove it")
	insertHeader(3, 51, "finalized")
	require.Equal(t, "provable", stage(id2))

	sent := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	_, err = pool.Exec(ctx, `update messages set executed_tx = 'e', executed_block = 7,
		executed_block_time = $2, executor = 'r' where id = $1`, id2, sent.Add(90*time.Second))
	require.NoError(t, err)
	var latency float64
	require.NoError(t, pool.QueryRow(ctx, "select stage, latency_seconds from message_status where id = $1", id2).Scan(new(string), &latency))
	require.Equal(t, "executed", stage(id2))
	require.InDelta(t, 90, latency, 0.001)
}

func TestOpenNeverEchoesTheURL(t *testing.T) {
	_, err := Open(context.Background(), "postgres://user:s3cret@[bad")
	require.Error(t, err)
	require.False(t, strings.Contains(err.Error(), "s3cret"))
	_, err = Open(context.Background(), "")
	require.Error(t, err)
}
