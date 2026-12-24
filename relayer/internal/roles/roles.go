// Package roles holds the relayer's active roles (SPEC §9.1): header-relay, watcher,
// executor and eth-updater. Each is a loop of idempotent steps. A step reads the chains
// (and, for work queues, the index), decides, and sends at most what the chains still
// need; a failed step is logged and retried on the next tick, so a crash or restart loses
// nothing that the chains or the index do not already hold.
package roles

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/tessera-bridge/tessera/internal/store"
)

// Metrics are shared by all roles, labelled by role.
type Metrics struct {
	steps   *prometheus.CounterVec
	errors  *prometheus.CounterVec
	actions *prometheus.CounterVec
	alerts  *prometheus.CounterVec
}

// NewMetrics registers the role metrics on reg.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		steps: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tessera_role_steps_total", Help: "Completed role steps.",
		}, []string{"role"}),
		errors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tessera_role_errors_total", Help: "Failed role steps.",
		}, []string{"role"}),
		actions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tessera_role_actions_total", Help: "Transactions a role confirmed, by kind.",
		}, []string{"role", "action"}),
		alerts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tessera_role_alerts_total", Help: "Conditions that need an operator, by kind.",
		}, []string{"role", "alert"}),
	}
	reg.MustRegister(m.steps, m.errors, m.actions, m.alerts)
	return m
}

// Role is one loop.
type Role interface {
	Name() string
	Step(ctx context.Context) error
}

// Runner drives a role on an interval and tracks when it last succeeded.
type Runner struct {
	role    Role
	m       *Metrics
	lastOK  atomic.Int64 // unix nanos
	started time.Time
}

// NewRunner wraps a role.
func NewRunner(r Role, m *Metrics) *Runner { return &Runner{role: r, m: m, started: time.Now()} }

// Run steps the role every interval until ctx ends. Step errors are logged and counted,
// never fatal: the next step retries from chain state.
func (r *Runner) Run(ctx context.Context, interval time.Duration) error {
	t := time.NewTicker(interval)
	defer t.Stop()
	name := r.role.Name()
	for {
		if err := r.step(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			r.m.errors.WithLabelValues(name).Inc()
			slog.Error("role step failed", "role", name, "err", err)
		} else {
			r.m.steps.WithLabelValues(name).Inc()
			r.lastOK.Store(time.Now().UnixNano())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// step runs one step. A panic is a failed step, not the end of the process: the roles beside
// this one, the watcher above all, must keep running.
func (r *Runner) step(ctx context.Context) (err error) {
	defer recoverAs(&err)
	return r.role.Step(ctx)
}

// recoverAs turns a panic of the function deferring it into its error.
func recoverAs(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
	}
}

// Ready fails when the role has not completed a step within maxAge.
func (r *Runner) Ready(maxAge time.Duration) error {
	last := r.lastOK.Load()
	if last == 0 {
		if time.Since(r.started) < maxAge {
			return fmt.Errorf("%s: no step completed yet", r.role.Name())
		}
		return fmt.Errorf("%s: no step completed in %s", r.role.Name(), time.Since(r.started).Round(time.Second))
	}
	if age := time.Since(time.Unix(0, last)); age > maxAge {
		return fmt.Errorf("%s: last step completed %s ago", r.role.Name(), age.Round(time.Second))
	}
	return nil
}

// backoff spaces out retries of one failing item (a message whose execution reverts),
// so it neither blocks the queue nor spends RPC calls every tick.
type backoff struct {
	next map[[32]byte]time.Time
	fail map[[32]byte]int
}

const (
	backoffBase = 30 * time.Second
	backoffMax  = time.Hour
)

func newBackoff() *backoff {
	return &backoff{next: map[[32]byte]time.Time{}, fail: map[[32]byte]int{}}
}

func (b *backoff) ready(id [32]byte, now time.Time) bool { return !now.Before(b.next[id]) }

func (b *backoff) failed(id [32]byte, now time.Time) time.Duration {
	b.fail[id]++
	d := backoffBase << min(b.fail[id]-1, 7)
	d = min(d, backoffMax)
	b.next[id] = now.Add(d)
	return d
}

func (b *backoff) done(id [32]byte) {
	delete(b.next, id)
	delete(b.fail, id)
}

// pendingMessages reads one chain's unexecuted messages from the index.
func pendingMessages(ctx context.Context, st *store.Store, src store.Chain) ([]store.PendingMessage, error) {
	var out []store.PendingMessage
	err := st.InTx(ctx, func(w store.Writer) error {
		var err error
		out, err = w.PendingMessages(ctx, src, store.MaxPage)
		return err
	})
	return out, err
}

// pendingHeaders reads the unresolved Tendermint headers from the index.
func pendingHeaders(ctx context.Context, st *store.Store) ([]store.PendingHeader, error) {
	var out []store.PendingHeader
	err := st.InTx(ctx, func(w store.Writer) error {
		var err error
		out, err = w.PendingHeaders(ctx, store.MaxPage)
		return err
	})
	return out, err
}
