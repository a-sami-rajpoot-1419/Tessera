package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/signal"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/spf13/cobra"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/config"
	"github.com/tessera-bridge/tessera/internal/cosmwasm"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/ethereum"
	"github.com/tessera-bridge/tessera/internal/indexer"
	"github.com/tessera-bridge/tessera/internal/report"
	"github.com/tessera-bridge/tessera/internal/roles"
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
see .env.example and docs/run-a-relayer.md.`,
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
	loops, acc, err := buildRoles(startCtx, cfg, dep, st, sep, neu, reg)
	if err != nil {
		return err
	}
	var reporter *report.Sender
	if cfg.ReportURL != "" {
		reporter, err = report.NewSender(cfg.ReportURL, dep.Network, cfg.EVMKey,
			report.Domain{ChainID: dep.Sepolia.ChainID, BondManager: dep.Sepolia.Contracts.BondManager})
		if err != nil {
			return err
		}
		slog.Info("signed reports enabled", "endpoint", reporter.Endpoint(), "signer", reporter.Address())
	}
	readyAge := 3*cfg.PollInterval + time.Minute

	roleNames := make([]string, len(cfg.Roles))
	for i, r := range cfg.Roles {
		roleNames[i] = string(r)
	}

	ctx, cancelAll := context.WithCancel(ctx)
	defer cancelAll()
	n := len(loops) + 3
	errc := make(chan error, n)
	var claimed atomic.Bool
	ready := func() error {
		if !claimed.Load() {
			return errors.New("waiting for another process to stop using this operator's accounts")
		}
		var errs []error
		for _, l := range loops {
			errs = append(errs, l.ready(readyAge))
		}
		return errors.Join(errs...)
	}
	// Health comes before the claim: a platform that starts the new version first stops the old
	// one, which still holds the accounts, only once the new one is healthy.
	go func() {
		err := server.Run(ctx, cfg.HTTPAddr, reg, ready)
		if err != nil {
			cancelAll()
		}
		errc <- err
	}()
	claim, err := store.NewClaim(ctx, pool, acc.all()...)
	if err != nil {
		cancelAll()
		return <-errc // the server's failure, or nil after an interrupt
	}
	defer claim.Close() // after every role has stopped
	claimed.Store(true)
	hb := store.Heartbeat{Operator: cfg.Operator, Roles: roleNames, Version: Version, StartedAt: time.Now().UTC()}
	if err := st.Heartbeat(ctx, hb); err != nil {
		return err
	}
	slog.Info("relayer started", "network", dep.Network, "operator", cfg.Operator, "roles", roleNames, "version", Version)

	go func() { errc <- claim.Keep(ctx) }()
	for _, l := range loops {
		go func() { errc <- l.run(ctx, cfg.PollInterval) }()
	}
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
				if reporter != nil {
					sendReport(ctx, reporter, st, cfg, roleNames, acc.neutron)
				}
			}
		}
	}()

	// The first goroutine to stop decides the outcome; the rest stop with ctx.
	var first error
	for range n {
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

// sendReport posts one signed report. A failure is logged and not retried: the next tick
// sends a fresh one, and the website keeps only the newest.
func sendReport(ctx context.Context, s *report.Sender, st *store.Store, cfg *config.Config, roles []string, neutronAddr string) {
	r := report.Report{Operator: cfg.Operator, Roles: roles, Version: Version, NeutronAddress: neutronAddr}
	if cfg.Has(config.RoleIndexer) {
		var err error
		if r.SepoliaBlock, _, err = st.Cursor(ctx, store.Sepolia, indexer.Stream); err != nil {
			slog.Warn("report skipped: sepolia cursor", "err", err)
			return
		}
		if r.NeutronHeight, _, err = st.Cursor(ctx, store.Neutron, indexer.Stream); err != nil {
			slog.Warn("report skipped: neutron cursor", "err", err)
			return
		}
	}
	rctx, cancel := context.WithTimeout(ctx, heartbeatInterval/2)
	defer cancel()
	if err := s.Send(rctx, r, time.Now()); err != nil && ctx.Err() == nil {
		slog.Warn("signed report not accepted", "err", err)
	}
}

// loop is a started role: its run loop and readiness.
type loop struct {
	run   func(ctx context.Context, interval time.Duration) error
	ready func(maxAge time.Duration) error
}

// accounts are the addresses this process sends from; empty without a key.
type accounts struct{ sepolia, neutron string }

func (a accounts) all() []string {
	return slices.DeleteFunc([]string{a.sepolia, a.neutron}, func(s string) bool { return s == "" })
}

// buildRoles creates the enabled roles, loading only the keys they need.
func buildRoles(ctx context.Context, cfg *config.Config, dep *deployments.Deployment, st *store.Store,
	sep *evm.Client, neu *cosmos.Client, reg prometheus.Registerer,
) ([]loop, accounts, error) {
	var loops []loop
	var acc accounts
	if cfg.Has(config.RoleIndexer) {
		ix, err := indexer.New(st, dep, sep, neu, indexer.NewMetrics(reg))
		if err != nil {
			return nil, acc, err
		}
		loops = append(loops, loop{run: ix.Run, ready: ix.Ready})
	}
	var sender *evm.Sender
	if cfg.EVMKey != "" {
		var err error
		if sender, err = sep.NewSender(cfg.EVMKey); err != nil {
			return nil, acc, err
		}
		acc.sepolia = sender.Address().Hex()
		slog.Info("sepolia account loaded", "address", sender.Address())
	}
	var signer *cosmwasm.Signer
	if cfg.NeutronMnemonic != "" {
		key, err := cosmwasm.KeyFromMnemonic(cfg.NeutronMnemonic)
		if err != nil {
			return nil, acc, err
		}
		if signer, err = cosmwasm.NewSigner(neu, dep.Neutron.Chain, key); err != nil {
			return nil, acc, err
		}
		acc.neutron = signer.Address()
		slog.Info("neutron account loaded", "address", signer.Address())
	}
	m := roles.NewMetrics(reg)
	add := func(r roles.Role) {
		rr := roles.NewRunner(r, m)
		loops = append(loops, loop{run: rr.Run, ready: rr.Ready})
	}
	if cfg.Has(config.RoleHeaderRelay) {
		r, err := roles.NewHeaderRelay(ctx, dep, sender, neu, st, m, cfg.Has(config.RoleWatcher))
		if err != nil {
			return nil, acc, err
		}
		add(r)
	}
	if cfg.Has(config.RoleWatcher) {
		w, err := roles.NewWatcher(ctx, dep.Sepolia.Contracts.TendermintLightClient, sender, neu, m)
		if err != nil {
			return nil, acc, err
		}
		add(w)
	}
	if cfg.Has(config.RoleEthUpdater) {
		b, err := ethereum.NewBeacon(cfg.BeaconURL)
		if err != nil {
			return nil, acc, err
		}
		add(roles.NewEthUpdater(dep, neu, signer, b, sep, st, m))
	}
	if cfg.Has(config.RoleExecutor) {
		e, err := roles.NewExecutor(dep, st, m, sender, neu, signer, roles.Policy{MinFee: cfg.MinFee, Watches: cfg.Has(config.RoleWatcher)})
		if err != nil {
			return nil, acc, err
		}
		add(e)
	}
	return loops, acc, nil
}
