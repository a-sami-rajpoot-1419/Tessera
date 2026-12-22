// Package cli is the tessera command: `migrate` applies the database schema and `run`
// starts relayer roles.
package cli

import (
	"log/slog"
	"os"

	"github.com/spf13/cobra"
)

// Version is the relayer's version, reported in its heartbeat. Release builds set it
// with -ldflags "-X github.com/tessera-bridge/tessera/internal/cli.Version=…".
var Version = "2.0.0-dev"

func NewRootCmd() *cobra.Command {
	var verbose bool
	root := &cobra.Command{
		Use:           "tessera",
		Short:         "Tessera relayer: indexer and bridge roles",
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: false,
		PersistentPreRun: func(_ *cobra.Command, _ []string) {
			level := slog.LevelInfo
			if verbose {
				level = slog.LevelDebug
			}
			slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))
		},
	}
	root.PersistentFlags().BoolVar(&verbose, "verbose", false, "debug logging")
	root.AddCommand(newMigrateCmd(), newRunCmd(), newBondCmd())
	return root
}
