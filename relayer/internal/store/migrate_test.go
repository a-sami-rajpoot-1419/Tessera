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

// migratorRole stands in for Supabase's postgres role: it owns the database and may
// create roles, but it is not a superuser, so ownership and grant mistakes fail here as
// they would on Supabase.
const migratorRole = "tessera_test_migrator"

type testEnv struct {
	super    *pgxpool.Pool // superuser on the test database: fault injection and catalog reads
	migrator *pgxpool.Pool // what `tessera migrate` uses in production
	url      url.URL
}

// newEnv creates an empty database on the server named by TESSERA_TEST_DATABASE_URL (a
// superuser URL for a disposable local Postgres with trust auth) and drops it afterwards.
func newEnv(t *testing.T) *testEnv {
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

	// Cluster-wide roles; a server may already have them from an earlier run.
	for _, stmt := range []string{
		"create role " + migratorRole + " login createrole",
		"create role anon nologin noinherit",
		"create role authenticated nologin noinherit",
		"create role service_role nologin noinherit",
	} {
		if _, err := root.Exec(ctx, stmt); err != nil && pgCode(err) != "42710" { // duplicate_object
			require.NoError(t, err, stmt)
		}
	}

	buf := make([]byte, 6)
	_, err = rand.Read(buf)
	require.NoError(t, err)
	name := "tessera_test_" + hex.EncodeToString(buf)
	_, err = root.Exec(ctx, "create database "+pgx.Identifier{name}.Sanitize()+" owner "+migratorRole) // nosemgrep: go.lang.security.audit.sqli.pgx-sqli.pgx-sqli -- DDL takes no bind parameters; the identifier is quoted by pgx.Identifier
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := root.Exec(ctx, "drop database "+pgx.Identifier{name}.Sanitize()+" with (force)") // nosemgrep: go.lang.security.audit.sqli.pgx-sqli.pgx-sqli -- DDL takes no bind parameters; the identifier is quoted by pgx.Identifier
		require.NoError(t, err)
	})

	u, err := url.Parse(admin)
	require.NoError(t, err)
	u.Path = "/" + name
	env := &testEnv{url: *u}
	env.super = env.open(t, "")
	env.migrator = env.open(t, migratorRole)

	// Worst-case defaults, beyond Supabase's: the API roles get every privilege on
	// whatever the migrating role creates. The migrations' revokes must undo this.
	_, err = env.super.Exec(ctx, `grant usage on schema public to anon, authenticated, service_role`)
	require.NoError(t, err)
	_, err = env.migrator.Exec(ctx, `
		alter default privileges grant all on tables to anon, authenticated, service_role;
		alter default privileges grant all on functions to anon, authenticated, service_role;
		alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
		alter default privileges in schema public grant all on functions to anon, authenticated, service_role`)
	require.NoError(t, err)
	return env
}

// open connects as the server's superuser, switched to role if one is given. With trust
// auth the migrator logs in as itself; other roles are NOLOGIN and use SET ROLE.
func (e *testEnv) open(t *testing.T, role string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(e.url.String())
	require.NoError(t, err)
	switch role {
	case "":
	case migratorRole:
		cfg.ConnConfig.User = migratorRole
	default:
		cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
			_, err := c.Exec(ctx, "set role "+pgx.Identifier{role}.Sanitize()) // nosemgrep: go.lang.security.audit.sqli.pgx-sqli.pgx-sqli -- SET takes no bind parameters; the identifier is quoted by pgx.Identifier
			return err
		}
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	require.NoError(t, pool.Ping(context.Background()))
	t.Cleanup(pool.Close)
	return pool
}

func (e *testEnv) migrate(t *testing.T) {
	t.Helper()
	_, err := Migrate(context.Background(), e.migrator)
	require.NoError(t, err)
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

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

	pending, err := Pending(ctx, env.migrator)
	require.NoError(t, err)
	require.Len(t, pending, len(all), "a fresh database has everything pending")

	applied, err := Migrate(ctx, env.migrator)
	require.NoError(t, err)
	require.Len(t, applied, len(all))
	again, err := Migrate(ctx, env.migrator)
	require.NoError(t, err)
	require.Empty(t, again, "a second run applies nothing")
	pending, err = Pending(ctx, env.migrator)
	require.NoError(t, err)
	require.Empty(t, pending)

	_, err = env.super.Exec(ctx, "update tessera_admin.migrations set checksum = 'x' where version = $1", all[0].Version)
	require.NoError(t, err)
	_, err = Migrate(ctx, env.migrator)
	require.ErrorIs(t, err, ErrChecksumMismatch)
	_, err = Pending(ctx, env.migrator)
	require.ErrorIs(t, err, ErrChecksumMismatch)

	_, err = env.super.Exec(ctx, "update tessera_admin.migrations set checksum = $1 where version = $2", all[0].Checksum, all[0].Version)
	require.NoError(t, err)
	_, err = env.super.Exec(ctx, "insert into tessera_admin.migrations (version, checksum) values ('9999_future', 'x')")
	require.NoError(t, err)
	_, err = Migrate(ctx, env.migrator)
	require.ErrorContains(t, err, "9999_future")
	_, err = Pending(ctx, env.migrator)
	require.ErrorContains(t, err, "9999_future")

	// A stale binary changes nothing on a newer database, even with its own files pending.
	_, err = env.super.Exec(ctx, "delete from tessera_admin.migrations where version = $1", all[len(all)-1].Version)
	require.NoError(t, err)
	applied, err = Migrate(ctx, env.migrator)
	require.ErrorContains(t, err, "9999_future")
	require.Empty(t, applied)
	var n int
	require.NoError(t, env.super.QueryRow(ctx, "select count(*) from tessera_admin.migrations where version = $1",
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
			results[i], errs[i] = Migrate(context.Background(), env.migrator)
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
	applied, err := apply(ctx, env.migrator, ms)
	require.Equal(t, []string{"0001_a"}, applied)
	require.Equal(t, "22012", pgCode(err), "division_by_zero: %v", err)

	var b, recorded bool
	require.NoError(t, env.super.QueryRow(ctx, "select to_regclass('public.b') is not null").Scan(&b))
	require.False(t, b, "0002's first statement rolled back")
	require.NoError(t, env.super.QueryRow(ctx,
		"select exists (select 1 from tessera_admin.migrations where version = '0002_b')").Scan(&recorded))
	require.False(t, recorded)

	// A migration that cannot take its lock fails fast instead of queueing behind it.
	tx, err := env.super.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "lock table a in access share mode")
	require.NoError(t, err)
	start := time.Now()
	_, err = apply(ctx, env.migrator, []Migration{ms[0], {Version: "0002_c", SQL: "alter table a add column y int;", Checksum: "c"}})
	require.Equal(t, "55P03", pgCode(err), "lock_not_available: %v", err)
	require.Less(t, time.Since(start), 30*time.Second)
}

func TestAuditIsCleanAfterMigrating(t *testing.T) {
	env := newEnv(t)
	env.migrate(t)
	violations, err := Audit(context.Background(), env.migrator)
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
		{`create function tessera_api.evil(t text) returns void language plpgsql security definer
		  set search_path = '' as $$ begin execute t; end $$`, "uses dynamic SQL"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			tx, err := env.super.Begin(ctx)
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
