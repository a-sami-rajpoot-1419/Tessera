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
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationLockKey serializes concurrent `tessera migrate` runs (any constant works;
// it only has to be the same for every run).
const migrationLockKey int64 = 0x7465737365726131 // "tessera1"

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
		if e.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		body, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		out = append(out, Migration{
			Version:  strings.TrimSuffix(name, ".sql"),
			SQL:      string(body),
			Checksum: hex.EncodeToString(sum[:]),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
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
		)`); err != nil {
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

	known := map[string]bool{}
	var done []string
	for _, m := range migrations {
		known[m.Version] = true
		if sum, ok := applied[m.Version]; ok {
			if sum != m.Checksum {
				return done, fmt.Errorf("%w: %s", ErrChecksumMismatch, m.Version)
			}
			continue
		}
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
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
	for v := range applied {
		if !known[v] {
			return done, fmt.Errorf("database has migration %s that this binary does not know; deploy a newer binary", v)
		}
	}
	return done, nil
}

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
