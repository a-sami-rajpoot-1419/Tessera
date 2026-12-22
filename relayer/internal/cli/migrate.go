package cli

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/tessera-bridge/tessera/internal/store"
)

// migrateTimeout bounds a migration run, so a stuck lock or network fails loudly.
const migrateTimeout = 5 * time.Minute

func newMigrateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "migrate",
		Short: "Apply the embedded database schema (uses TESSERA_DATABASE_ADMIN_URL)",
		Args:  cobra.NoArgs,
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
			applied, err := store.Migrate(ctx, pool)
			if err != nil {
				return err
			}
			slog.Info("database schema up to date", "applied", applied)
			return nil
		},
	}
}
