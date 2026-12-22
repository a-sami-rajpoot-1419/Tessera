package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/spf13/cobra"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/config"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/indexer"
	"github.com/tessera-bridge/tessera/internal/server"
	"github.com/tessera-bridge/tessera/internal/store"
)

// heartbeatInterval is how often the relayers row is refreshed.
const heartbeatInterval = 30 * time.Second

// startupTimeout bounds connecting to the chains and the database.
const startupTimeout = 2 * time.Minute

func newRunCmd() *cobra.Command {
	var roles string
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run relayer roles until interrupted",
		Long: `Runs the given roles against the deployment in $TESSERA_DEPLOYMENTS_DIR/$TESSERA_NETWORK.json.
Configuration is read from the environment and validated before anything starts;
see .env.example and docs/07-developer-guide.mdx.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.FromEnv(roles)
			if err != nil {
				return fmt.Errorf("configuration:\n%w", err)
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			return run(ctx, cfg)
		},
	}
	cmd.Flags().StringVar(&roles, "roles", "", "comma-separated roles to run: "+fmt.Sprint(config.AllRoles))
	return cmd
}

func run(ctx context.Context, cfg *config.Config) error {
	dep, err := deployments.Load(cfg.DeploymentsDir, cfg.Network)
	if err != nil {
		return err
	}
	startCtx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()

	pool, err := store.Open(startCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	st, err := store.New(startCtx, pool)
	if err != nil {
		return err
	}
	sep, err := evm.Dial(startCtx, cfg.SepoliaRPC, dep.Sepolia.ChainID)
	if err != nil {
		return err
	}
	defer sep.Close()
	neu, err := cosmos.Dial(startCtx, cfg.NeutronRPC, dep.Neutron.ChainID)
	if err != nil {
		return err
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	ix, err := indexer.New(st, dep, sep, neu, indexer.NewMetrics(reg))
	if err != nil {
		return err
	}
	readyAge := 3*cfg.PollInterval + time.Minute

	started := time.Now().UTC()
	roleNames := make([]string, len(cfg.Roles))
	for i, r := range cfg.Roles {
		roleNames[i] = string(r)
	}
	hb := store.Heartbeat{Operator: cfg.Operator, Roles: roleNames, Version: Version, StartedAt: started}
	if err := st.Heartbeat(startCtx, hb); err != nil {
		return err
	}
	slog.Info("relayer started", "network", dep.Network, "operator", cfg.Operator, "roles", roleNames, "version", Version)

	ctx, cancelAll := context.WithCancel(ctx)
	defer cancelAll()
	errc := make(chan error, 3)
	go func() { errc <- server.Run(ctx, cfg.HTTPAddr, reg, func() error { return ix.Ready(readyAge) }) }()
	go func() { errc <- ix.Run(ctx, cfg.PollInterval) }()
	go func() {
		t := time.NewTicker(heartbeatInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				errc <- nil
				return
			case <-t.C:
				if err := st.Heartbeat(ctx, hb); err != nil && ctx.Err() == nil {
					slog.Error("heartbeat failed", "err", err)
				}
			}
		}
	}()

	// The first goroutine to stop decides the outcome; the rest stop with ctx.
	var first error
	for range 3 {
		err := <-errc
		if first == nil && err != nil {
			first = err
			// A failed server or role is fatal: stop the others so the supervisor restarts us.
			cancelAll()
		}
	}
	if first != nil && !errors.Is(first, context.Canceled) {
		return first
	}
	slog.Info("relayer stopped")
	return nil
}
