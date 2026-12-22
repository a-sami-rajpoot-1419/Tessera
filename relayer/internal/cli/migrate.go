package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/tessera-bridge/tessera/internal/store"
)

// migrateTimeout bounds a migration run, so a stuck lock or network fails loudly.
const migrateTimeout = 5 * time.Minute

func newMigrateCmd() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Apply the embedded database schema and audit access (uses TESSERA_DATABASE_ADMIN_URL)",
		Long: `Applies every embedded migration the database lacks, in order, each in its own
transaction under an advisory lock, then audits the catalog against the access model.

With --check it changes nothing: it fails if a migration is pending, an applied one was
edited, the database is newer than this binary, or the audit finds a violation.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			url := os.Getenv("TESSERA_DATABASE_ADMIN_URL")
			if url == "" {
				return errors.New("TESSERA_DATABASE_ADMIN_URL is not set")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), migrateTimeout)
			defer cancel()
			pool, err := store.Open(ctx, url)
			if err != nil {
				return err
			}
			defer pool.Close()

			if check {
				pending, err := store.Pending(ctx, pool)
				if err != nil {
					return err
				}
				if len(pending) > 0 {
					return fmt.Errorf("pending migrations: %s", strings.Join(pending, ", "))
				}
			} else {
				applied, err := store.Migrate(ctx, pool)
				if err != nil {
					return err
				}
				slog.Info("migrations applied", "versions", applied)
			}
			violations, err := store.Audit(ctx, pool)
			if err != nil {
				return err
			}
			if len(violations) > 0 {
				return fmt.Errorf("database access audit failed:\n  %s", strings.Join(violations, "\n  "))
			}
			slog.Info("database schema up to date and access audit clean")
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "verify only: fail on pending migrations or audit violations")
	return cmd
}
