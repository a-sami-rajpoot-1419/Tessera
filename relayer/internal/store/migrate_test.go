package store

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/testdb"
)

// migratorRole stands in for Supabase's postgres role (see testdb).
const migratorRole = testdb.MigratorRole

type testEnv struct{ *testdb.Env }

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	e := testdb.New(t)
	return &testEnv{Env: e}
}

func (e *testEnv) open(t *testing.T, role string) *pgxpool.Pool { return e.Open(t, role) }

func (e *testEnv) migrate(t *testing.T) {
	t.Helper()
	_, err := Migrate(context.Background(), e.Migrator)
	require.NoError(t, err)
}

func pgCode(err error) string { return testdb.Code(err) }

const insufficientPrivilege = "42501"

func TestEmbeddedMigrationsAreWellFormed(t *testing.T) {
	ms, err := Migrations()
	require.NoError(t, err)
	require.NotEmpty(t, ms)
	latest, err := LatestVersion()
	require.NoError(t, err)
	require.Equal(t, ms[len(ms)-1].Version, latest)

	for _, name := range []string{"1_init.sql", "0001_Init.sql", "0001-init.sql", "0001_init.txt"} {
		_, err = parseMigration(name, nil)
		require.ErrorContains(t, err, "NNNN_lower_snake", name)
	}
	for _, body := range []string{"begin;\ncreate table x ();", "create table x ();\n  COMMIT ;", "rollback;", "start transaction;"} {
		_, err = parseMigration("0001_x.sql", []byte(body))
		require.ErrorContains(t, err, "transaction control", body)
	}
	// "begin" and "end" inside a function body are not transaction control.
	_, err = parseMigration("0001_x.sql", []byte("create function f() returns void language plpgsql as $$\nbegin\nend\n$$;"))
	require.NoError(t, err)

	require.ErrorContains(t, checkSequence([]Migration{{Version: "0001_a"}, {Version: "0003_b"}}), "expected number 0002")
	require.ErrorContains(t, checkSequence([]Migration{{Version: "0001_a"}, {Version: "0001_b"}}), "expected number 0002")
	require.ErrorContains(t, checkSequence([]Migration{{Version: "0002_a"}}), "expected number 0001")
}

func TestMigrateIsIdempotentAndDetectsDrift(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	all, err := Migrations()
	require.NoError(t, err)

	pending, err := Pending(ctx, env.Migrator)
	require.NoError(t, err)
	require.Len(t, pending, len(all), "a fresh database has everything pending")

	applied, err := Migrate(ctx, env.Migrator)
	require.NoError(t, err)
	require.Len(t, applied, len(all))
	again, err := Migrate(ctx, env.Migrator)
	require.NoError(t, err)
	require.Empty(t, again, "a second run applies nothing")
	pending, err = Pending(ctx, env.Migrator)
	require.NoError(t, err)
	require.Empty(t, pending)

	_, err = env.Super.Exec(ctx, "update tessera_admin.migrations set checksum = 'x' where version = $1", all[0].Version)
	require.NoError(t, err)
	_, err = Migrate(ctx, env.Migrator)
	require.ErrorIs(t, err, ErrChecksumMismatch)
	_, err = Pending(ctx, env.Migrator)
	require.ErrorIs(t, err, ErrChecksumMismatch)

	_, err = env.Super.Exec(ctx, "update tessera_admin.migrations set checksum = $1 where version = $2", all[0].Checksum, all[0].Version)
	require.NoError(t, err)
	_, err = env.Super.Exec(ctx, "insert into tessera_admin.migrations (version, checksum) values ('9999_future', 'x')")
	require.NoError(t, err)
	_, err = Migrate(ctx, env.Migrator)
	require.ErrorContains(t, err, "9999_future")
	_, err = Pending(ctx, env.Migrator)
	require.ErrorContains(t, err, "9999_future")

	// A stale binary changes nothing on a newer database, even with its own files pending.
	_, err = env.Super.Exec(ctx, "delete from tessera_admin.migrations where version = $1", all[len(all)-1].Version)
	require.NoError(t, err)
	applied, err = Migrate(ctx, env.Migrator)
	require.ErrorContains(t, err, "9999_future")
	require.Empty(t, applied)
	var n int
	require.NoError(t, env.Super.QueryRow(ctx, "select count(*) from tessera_admin.migrations where version = $1",
		all[len(all)-1].Version).Scan(&n))
	require.Zero(t, n)
}

func TestConcurrentMigrationsApplyOnce(t *testing.T) {
	env := newEnv(t)
	var wg sync.WaitGroup
	results := make([][]string, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = Migrate(context.Background(), env.Migrator)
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

// A failing migration rolls back whole and is not recorded; earlier ones stay applied.
func TestFailedMigrationLeavesNoTrace(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	ms := []Migration{
		{Version: "0001_a", SQL: "create table a (x int);", Checksum: "a"},
		{Version: "0002_b", SQL: "create table b (x int);\nselect 1 / 0;", Checksum: "b"},
	}
	applied, err := apply(ctx, env.Migrator, ms)
	require.Equal(t, []string{"0001_a"}, applied)
	require.Equal(t, "22012", pgCode(err), "division_by_zero: %v", err)

	var b, recorded bool
	require.NoError(t, env.Super.QueryRow(ctx, "select to_regclass('public.b') is not null").Scan(&b))
	require.False(t, b, "0002's first statement rolled back")
	require.NoError(t, env.Super.QueryRow(ctx,
		"select exists (select 1 from tessera_admin.migrations where version = '0002_b')").Scan(&recorded))
	require.False(t, recorded)

	// A migration that cannot take its lock fails fast instead of queueing behind it.
	tx, err := env.Super.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "lock table a in access share mode")
	require.NoError(t, err)
	start := time.Now()
	_, err = apply(ctx, env.Migrator, []Migration{ms[0], {Version: "0002_c", SQL: "alter table a add column y int;", Checksum: "c"}})
	require.Equal(t, "55P03", pgCode(err), "lock_not_available: %v", err)
	require.Less(t, time.Since(start), 30*time.Second)
}

func TestAuditIsCleanAfterMigrating(t *testing.T) {
	env := newEnv(t)
	env.migrate(t)
	violations, err := Audit(context.Background(), env.Migrator)
	require.NoError(t, err)
	require.Empty(t, violations)
}

// Each change breaks one rule of the access model; the audit must name it.
func TestAuditDetectsEachKindOfDrift(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	env.migrate(t)
	const fn = "tessera_api.get_cursor(text, text)"
	cases := []struct{ stmt, want string }{
		{"grant insert on tessera.messages to tessera_relayer", "tessera.messages: tessera_relayer has INSERT"},
		{"grant select on tessera.messages to tessera_relayer", "tessera.messages: tessera_relayer has SELECT"},
		{"grant select on public.messages to tessera_relayer", "messages: tessera_relayer has SELECT"},
		{"grant select on tessera.cursors to anon", "tessera.cursors: anon has SELECT"},
		{"grant select on tessera_admin.migrations to service_role", "tessera_admin.migrations: service_role has SELECT"},
		{"grant update on public.messages to anon", "messages: anon has UPDATE"},
		{"grant delete on tessera.relayers to tessera_writer", "tessera.relayers: tessera_writer has DELETE"},
		{"alter table tessera.cursors disable row level security", "table tessera.cursors: row-level security is off"},
		{"grant execute on function " + fn + " to anon", "executable by anon"},
		{"grant execute on function " + fn + " to public", "executable by PUBLIC"},
		{"grant execute on function tessera.check_block_time(timestamptz) to tessera_relayer", "check_block_time(timestamp with time zone): executable by tessera_relayer"},
		{"alter function " + fn + " security invoker", "is not SECURITY DEFINER"},
		{"alter function " + fn + " reset search_path", "does not set an empty search_path"},
		{"alter function " + fn + " owner to " + migratorRole, "is owned by " + migratorRole},
		{"revoke execute on function " + fn + " from tessera_relayer", "is not executable by tessera_relayer"},
		{"alter view public.relayers set (security_invoker = false)", "view relayers: not security_invoker"},
		{"grant usage on schema tessera to tessera_relayer", "schema tessera: tessera_relayer has USAGE"},
		{"grant create on schema public to tessera_relayer", "schema public: tessera_relayer has CREATE"},
		{"grant usage on schema tessera_api to anon", "schema tessera_api: anon has USAGE"},
		{"grant create on schema tessera_api to tessera_writer", "schema tessera_api: tessera_writer has CREATE"},
		{"grant select on tessera.rate_limits to tessera_web", "tessera.rate_limits: tessera_web has SELECT"},
		{"grant select on public.indexer_cursors to anon", "indexer_cursors: anon has SELECT"},
		{"grant insert on tessera.relayer_reports to tessera_web", "tessera.relayer_reports: tessera_web has INSERT"},
		{"grant delete on tessera.relayer_reports to tessera_writer", "tessera.relayer_reports: tessera_writer has DELETE"},
		{"grant execute on function tessera_web_api.rate_limit_hit(bytea, integer, integer) to tessera_relayer", "rate_limit_hit(bytea,integer,integer): executable by tessera_relayer"},
		{"grant execute on function " + fn + " to tessera_web", "get_cursor(text,text): executable by tessera_web"},
		{"alter function tessera_web_api.rate_limit_hit(bytea, integer, integer) security invoker", "rate_limit_hit(bytea,integer,integer): is not SECURITY DEFINER"},
		{"grant usage on schema tessera_web_api to tessera_relayer", "schema tessera_web_api: tessera_relayer has USAGE"},
		{`create function tessera_api.evil(t text) returns void language plpgsql security definer
		  set search_path = '' as $$ begin execute t; end $$`, "uses dynamic SQL"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			tx, err := env.Super.Begin(ctx)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback(ctx) }()
			_, err = tx.Exec(ctx, c.stmt)
			require.NoError(t, err)
			rows, err := tx.Query(ctx, auditSQL)
			require.NoError(t, err)
			got, err := pgx.CollectRows(rows, pgx.RowTo[string])
			require.NoError(t, err)
			require.Contains(t, strings.Join(got, "\n"), c.want)
		})
	}
}

func TestOpenNeverEchoesTheURL(t *testing.T) {
	_, err := Open(context.Background(), "postgres://user:s3cret@[bad")
	require.Error(t, err)
	require.False(t, strings.Contains(err.Error(), "s3cret"))
	_, err = Open(context.Background(), "")
	require.Error(t, err)
}
