// Package store is the relayer's Postgres access: schema migrations and the
// indexer's writes. The schema lives in migrations/ and is embedded in the binary.
package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationLockKey serializes concurrent `tessera migrate` runs (any constant works;
// it only has to be the same for every run).
const migrationLockKey int64 = 0x7465737365726131 // "tessera1"

// A migration file is NNNN_name.sql, numbered from 0001 with no gaps, so the order is
// explicit and two branches adding the same number collide in review, not in production.
var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

// Migrate wraps each file in its own transaction; a file that manages transactions itself
// would break that, so it is refused.
var transactionControl = regexp.MustCompile(`(?im)^\s*(begin|commit|rollback|start\s+transaction|end)\s*;`)

// Bounds for one migration: a lock that cannot be taken quickly fails the run instead of
// queueing every reader behind it.
const (
	migrationLockTimeout      = "10s"
	migrationStatementTimeout = "5min"
)

// Migration is one embedded schema file.
type Migration struct {
	Version  string
	SQL      string
	Checksum string
}

// Migrations returns the embedded migrations in version order.
func Migrations() ([]Migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}
	out := make([]Migration, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			return nil, fmt.Errorf("migrations/%s: directories are not allowed", name)
		}
		body, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", name, err)
		}
		m, err := parseMigration(name, body)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	if err := checkSequence(out); err != nil {
		return nil, err
	}
	return out, nil
}

func parseMigration(name string, body []byte) (Migration, error) {
	if !migrationName.MatchString(name) {
		return Migration{}, fmt.Errorf("migration %s: name must match NNNN_lower_snake.sql", name)
	}
	if loc := transactionControl.FindIndex(body); loc != nil {
		return Migration{}, fmt.Errorf("migration %s: contains transaction control (%q); each file already runs in one transaction",
			name, strings.TrimSpace(string(body[loc[0]:loc[1]])))
	}
	sum := sha256.Sum256(body)
	return Migration{
		Version:  strings.TrimSuffix(name, ".sql"),
		SQL:      string(body),
		Checksum: hex.EncodeToString(sum[:]),
	}, nil
}

// checkSequence requires versions 0001, 0002, … with no gap or duplicate number.
func checkSequence(ms []Migration) error {
	for i, m := range ms {
		n, err := strconv.Atoi(m.Version[:4])
		if err != nil {
			return fmt.Errorf("migration %s: %w", m.Version, err)
		}
		if n != i+1 {
			return fmt.Errorf("migration %s: expected number %04d (numbers start at 0001 and have no gaps or duplicates)", m.Version, i+1)
		}
	}
	return nil
}

// LatestVersion is the newest embedded migration: the schema this binary is built for.
func LatestVersion() (string, error) {
	ms, err := Migrations()
	if err != nil {
		return "", err
	}
	if len(ms) == 0 {
		return "", errors.New("no embedded migrations")
	}
	return ms[len(ms)-1].Version, nil
}

// ErrChecksumMismatch means an applied migration's file was edited afterwards.
// Applied migrations are immutable; a change needs a new migration.
var ErrChecksumMismatch = errors.New("applied migration was modified")

// Migrate applies every embedded migration not yet recorded, each in its own
// transaction, under a session advisory lock so concurrent runs cannot interleave.
// It returns the versions it applied.
func Migrate(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	migrations, err := Migrations()
	if err != nil {
		return nil, err
	}
	return apply(ctx, pool, migrations)
}

func apply(ctx context.Context, pool *pgxpool.Pool, migrations []Migration) ([]string, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "select pg_advisory_lock($1)", migrationLockKey); err != nil {
		return nil, fmt.Errorf("take migration lock: %w", err)
	}
	defer func() {
		// A fresh context: the unlock must run even if ctx was cancelled.
		if _, err := conn.Exec(context.Background(), "select pg_advisory_unlock($1)", migrationLockKey); err != nil {
			slog.Error("release migration lock", "err", err)
		}
	}()

	if _, err := conn.Exec(ctx, `
		create schema if not exists tessera_admin;
		revoke all on schema tessera_admin from public;
		create table if not exists tessera_admin.migrations (
			version    text primary key,
			checksum   text not null,
			applied_at timestamptz not null default now()
		);
		revoke all on tessera_admin.migrations from public`); err != nil {
		return nil, fmt.Errorf("create migrations table: %w", err)
	}

	applied := map[string]string{}
	rows, err := conn.Query(ctx, "select version, checksum from tessera_admin.migrations")
	if err != nil {
		return nil, fmt.Errorf("read applied migrations: %w", err)
	}
	for rows.Next() {
		var v, c string
		if err := rows.Scan(&v, &c); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan applied migration: %w", err)
		}
		applied[v] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read applied migrations: %w", err)
	}

	// Refuse a database newer than this binary before changing anything.
	known := map[string]bool{}
	for _, m := range migrations {
		known[m.Version] = true
	}
	var unknown []string
	for v := range applied {
		if !known[v] {
			unknown = append(unknown, v)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("database has migrations this binary does not know (%s); deploy a newer binary", strings.Join(unknown, ", "))
	}

	var done []string
	for _, m := range migrations {
		if sum, ok := applied[m.Version]; ok {
			if sum != m.Checksum {
				return done, fmt.Errorf("%w: %s", ErrChecksumMismatch, m.Version)
			}
			continue
		}
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "select set_config('lock_timeout', $1, true), set_config('statement_timeout', $2, true)",
				migrationLockTimeout, migrationStatementTimeout); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, m.SQL); err != nil {
				return err
			}
			_, err := tx.Exec(ctx,
				"insert into tessera_admin.migrations (version, checksum) values ($1, $2)",
				m.Version, m.Checksum)
			return err
		}); err != nil {
			return done, fmt.Errorf("apply migration %s: %w", m.Version, err)
		}
		done = append(done, m.Version)
	}
	return done, nil
}

// Pending reports the embedded migrations the database has not applied, without
// changing anything. It fails like Migrate on an edited or unknown applied migration,
// so `tessera migrate --check` can gate a deploy.
func Pending(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	migrations, err := Migrations()
	if err != nil {
		return nil, err
	}
	var exists bool
	if err := pool.QueryRow(ctx, "select to_regclass('tessera_admin.migrations') is not null").Scan(&exists); err != nil {
		return nil, fmt.Errorf("look for the migrations table: %w", err)
	}
	applied := map[string]string{}
	if exists {
		rows, err := pool.Query(ctx, "select version, checksum from tessera_admin.migrations")
		if err != nil {
			return nil, fmt.Errorf("read applied migrations: %w", err)
		}
		vs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([2]string, error) {
			var v [2]string
			err := r.Scan(&v[0], &v[1])
			return v, err
		})
		if err != nil {
			return nil, fmt.Errorf("read applied migrations: %w", err)
		}
		for _, v := range vs {
			applied[v[0]] = v[1]
		}
	}
	var pending []string
	for _, m := range migrations {
		sum, ok := applied[m.Version]
		switch {
		case !ok:
			pending = append(pending, m.Version)
		case sum != m.Checksum:
			return nil, fmt.Errorf("%w: %s", ErrChecksumMismatch, m.Version)
		}
		delete(applied, m.Version)
	}
	if len(applied) > 0 {
		unknown := make([]string, 0, len(applied))
		for v := range applied {
			unknown = append(unknown, v)
		}
		sort.Strings(unknown)
		return nil, fmt.Errorf("database has migrations this binary does not know (%s); deploy a newer binary", strings.Join(unknown, ", "))
	}
	return pending, nil
}

// maxConns is more than a relayer uses at once.
const maxConns = 4

// Open connects to Postgres and checks the connection. The URL must request TLS
// for any non-local host; Supabase URLs carry sslmode=require.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	if url == "" {
		return nil, errors.New("database URL is empty")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// pgx error messages can echo the URL; never wrap them.
		return nil, errors.New("database URL is not a valid Postgres connection string")
	}
	// pgx opens up to one connection per processor of the host, which on a large shared host
	// would use up a small database's limit.
	cfg.MaxConns = min(cfg.MaxConns, maxConns)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to %s: %w", cfg.ConnConfig.Host, err)
	}
	return pool, nil
}
