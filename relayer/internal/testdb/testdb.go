// Package testdb gives tests a disposable Postgres database that behaves like Supabase
// for the privileges that matter: it is owned by a non-superuser role that can create
// roles (as Supabase's postgres is), and the API roles receive default privileges on
// everything that role creates, so a missed revoke shows up in tests.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// MigratorRole stands in for Supabase's postgres role.
const MigratorRole = "tessera_test_migrator"

// Env is one test database.
type Env struct {
	Super    *pgxpool.Pool // superuser: fault injection and catalog reads
	Migrator *pgxpool.Pool // what `tessera migrate` uses in production
	url      url.URL
}

// New creates an empty database on the server named by TESSERA_TEST_DATABASE_URL (a
// superuser URL for a disposable local Postgres with trust auth) and drops it when the
// test ends. Without the variable the test is skipped locally and fails in CI.
func New(t *testing.T) *Env {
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
		"create role " + MigratorRole + " login createrole",
		"create role anon nologin noinherit",
		"create role authenticated nologin noinherit",
		"create role service_role nologin noinherit",
	} {
		if _, err := root.Exec(ctx, stmt); err != nil && Code(err) != "42710" { // duplicate_object
			require.NoError(t, err, stmt)
		}
	}

	// The devnet end-to-end run migrates this server as its superuser, so Tessera's roles may
	// exist without the migrator having created them. Give it what Postgres gives a creator:
	// the admin option, without inheriting or assuming the role. The lock covers test
	// packages that run at the same time.
	_, err = root.Exec(ctx, `do $$
		declare r name;
		begin
			perform pg_advisory_xact_lock(hashtext('tessera testdb roles'));
			for r in select rolname from pg_roles
				where rolname in ('tessera_writer', 'tessera_relayer', 'tessera_web')
				and not pg_has_role('`+MigratorRole+`', oid, 'MEMBER WITH ADMIN OPTION')
			loop
				execute format('grant %I to `+MigratorRole+` with admin true, inherit false, set false', r);
			end loop;
		end $$`)
	require.NoError(t, err)

	buf := make([]byte, 6)
	_, err = rand.Read(buf)
	require.NoError(t, err)
	name := "tessera_test_" + hex.EncodeToString(buf)
	_, err = root.Exec(ctx, "create database "+pgx.Identifier{name}.Sanitize()+" owner "+MigratorRole) // nosemgrep: go.lang.security.audit.sqli.pgx-sqli.pgx-sqli -- DDL takes no bind parameters; the identifier is quoted by pgx.Identifier
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := root.Exec(ctx, "drop database "+pgx.Identifier{name}.Sanitize()+" with (force)") // nosemgrep: go.lang.security.audit.sqli.pgx-sqli.pgx-sqli -- DDL takes no bind parameters; the identifier is quoted by pgx.Identifier
		require.NoError(t, err)
	})

	u, err := url.Parse(admin)
	require.NoError(t, err)
	u.Path = "/" + name
	env := &Env{url: *u}
	env.Super = env.Open(t, "")
	env.Migrator = env.Open(t, MigratorRole)

	// Worst-case defaults, beyond Supabase's: the API roles get every privilege on
	// whatever the migrating role creates. The migrations' revokes must undo this.
	_, err = env.Super.Exec(ctx, `grant usage on schema public to anon, authenticated, service_role`)
	require.NoError(t, err)
	_, err = env.Migrator.Exec(ctx, `
		alter default privileges grant all on tables to anon, authenticated, service_role;
		alter default privileges grant all on functions to anon, authenticated, service_role;
		alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
		alter default privileges in schema public grant all on functions to anon, authenticated, service_role`)
	require.NoError(t, err)
	return env
}

// Open connects as the server's superuser, switched to role if one is given. With trust
// auth the migrator logs in as itself; other roles are NOLOGIN and use SET ROLE.
func (e *Env) Open(t *testing.T, role string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(e.url.String())
	require.NoError(t, err)
	switch role {
	case "":
	case MigratorRole:
		cfg.ConnConfig.User = MigratorRole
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

// Code is the SQLSTATE of a Postgres error, or "".
func Code(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}
