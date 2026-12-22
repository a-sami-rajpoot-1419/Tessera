// Package indexer copies the deployment's contract events from both chains into the
// index, through the store's API. It reads Sepolia up to the finalized block and Neutron
// up to the latest committed block (CometBFT blocks are final), keeps one cursor per
// chain, and writes each batch together with its cursor in one transaction, so a restart
// resumes exactly where the last committed batch ended.
package indexer

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/store"
)

// Stream is the cursor name of the indexer on each chain.
const Stream = "events"

// Batch sizes: one transaction per batch, so a batch is also the unit of redo after a crash.
const (
	sepoliaBatch = 2000 // blocks; Logs splits further if the provider caps the range
	neutronBatch = 1000 // heights
)

// neutronConfirmations is how far behind the reported head the indexer reads Neutron.
// CometBFT reports a height once the block is stored, before it is executed, and indexes
// its transactions afterwards in a separate goroutine (cometbft v0.38 rpc/core/status.go,
// consensus/state.go, state/txindex/indexer_service.go). tx_search up to the head can
// therefore miss the newest block's transactions, and the cursor would move past them for
// good. Two blocks give the node's indexer a full block interval to finish.
const neutronConfirmations = 2

// Sepolia is what the indexer needs from an EVM client.
type Sepolia interface {
	FinalizedBlock(ctx context.Context) (uint64, error)
	Logs(ctx context.Context, from, to uint64, addrs []common.Address) ([]types.Log, error)
	BlockTime(ctx context.Context, n uint64) (time.Time, error)
}

// Neutron is what the indexer needs from a CometBFT client.
type Neutron interface {
	LatestHeight(ctx context.Context) (uint64, error)
	ContractTxs(ctx context.Context, from, to uint64, contracts []string) ([]cosmos.Tx, error)
	BlockTime(ctx context.Context, height int64) (time.Time, error)
}

var _ Sepolia = (*evm.Client)(nil)
var _ Neutron = (*cosmos.Client)(nil)

// Indexer runs the two sync loops.
type Indexer struct {
	store   *store.Store
	dep     *deployments.Deployment
	sepolia Sepolia
	neutron Neutron
	sd      *sepoliaDecoder
	nd      *neutronDecoder
	metrics *Metrics
	// Unix seconds of each chain's last successful sync, for readiness.
	lastOK [2]atomic.Int64
}

const (
	chainSepolia = 0
	chainNeutron = 1
)

// Metrics are the indexer's Prometheus series.
type Metrics struct {
	Height *prometheus.GaugeVec   // last indexed block per chain
	Head   *prometheus.GaugeVec   // newest final block per chain
	Errors *prometheus.CounterVec // failed sync rounds per chain
}

// NewMetrics registers the indexer's series.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		Height: prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "tessera_indexer_height", Help: "Last block indexed, per chain."}, []string{"chain"}),
		Head:   prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "tessera_indexer_head", Help: "Newest final block seen, per chain."}, []string{"chain"}),
		Errors: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "tessera_indexer_errors_total", Help: "Failed sync rounds, per chain."}, []string{"chain"}),
	}
	reg.MustRegister(m.Height, m.Head, m.Errors)
	return m
}

// New builds an indexer for a deployment.
func New(st *store.Store, dep *deployments.Deployment, sep Sepolia, neu Neutron, m *Metrics) (*Indexer, error) {
	sd, err := newSepoliaDecoder(dep)
	if err != nil {
		return nil, err
	}
	nd, err := newNeutronDecoder(dep)
	if err != nil {
		return nil, err
	}
	return &Indexer{store: st, dep: dep, sepolia: sep, neutron: neu, sd: sd, nd: nd, metrics: m}, nil
}

// Run syncs both chains every interval until ctx ends. A failing round is logged,
// counted and retried next interval; it never stops the other chain.
func (ix *Indexer) Run(ctx context.Context, interval time.Duration) error {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		ix.round(ctx, chainSepolia, store.Sepolia, ix.SyncSepolia)
		ix.round(ctx, chainNeutron, store.Neutron, ix.SyncNeutron)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// round syncs one chain until it is caught up, bounded so one chain cannot starve the other.
func (ix *Indexer) round(ctx context.Context, i int, chain store.Chain, sync func(context.Context) (bool, error)) {
	const maxBatchesPerRound = 50
	for n := 0; n < maxBatchesPerRound && ctx.Err() == nil; n++ {
		done, err := sync(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("indexer sync failed", "chain", chain, "err", err)
				ix.metrics.Errors.WithLabelValues(string(chain)).Inc()
			}
			return
		}
		ix.lastOK[i].Store(time.Now().Unix())
		if done {
			return
		}
	}
}

// Ready reports whether both chains synced successfully within maxAge.
func (ix *Indexer) Ready(maxAge time.Duration) error {
	now := time.Now().Unix()
	for i, chain := range []store.Chain{store.Sepolia, store.Neutron} {
		last := ix.lastOK[i].Load()
		if last == 0 || now-last > int64(maxAge.Seconds()) {
			return fmt.Errorf("%s index has not synced in the last %s", chain, maxAge)
		}
	}
	return nil
}

// SyncSepolia indexes the next batch of finalized Sepolia blocks. It returns true once
// the index has reached the finalized head.
func (ix *Indexer) SyncSepolia(ctx context.Context) (bool, error) {
	from, err := ix.next(ctx, store.Sepolia, ix.dep.Sepolia.StartBlock)
	if err != nil {
		return false, err
	}
	head, err := ix.sepolia.FinalizedBlock(ctx)
	if err != nil {
		return false, err
	}
	ix.metrics.Head.WithLabelValues(string(store.Sepolia)).Set(float64(head))
	if from > head {
		return true, nil
	}
	to := min(head, from+sepoliaBatch-1)
	logs, err := ix.sepolia.Logs(ctx, from, to, ix.sd.addresses())
	if err != nil {
		return false, err
	}
	times := map[uint64]time.Time{}
	ops, err := ix.sd.decode(logs, func(n uint64) (time.Time, error) {
		if t, ok := times[n]; ok {
			return t, nil
		}
		t, err := ix.sepolia.BlockTime(ctx, n)
		times[n] = t
		return t, err
	})
	if err != nil {
		return false, err
	}
	if err := ix.commit(ctx, store.Sepolia, ops, to); err != nil {
		return false, err
	}
	return to == head, nil
}

// SyncNeutron indexes the next batch of committed Neutron heights.
func (ix *Indexer) SyncNeutron(ctx context.Context) (bool, error) {
	from, err := ix.next(ctx, store.Neutron, ix.dep.Neutron.StartHeight)
	if err != nil {
		return false, err
	}
	head, err := ix.neutron.LatestHeight(ctx)
	if err != nil {
		return false, err
	}
	ix.metrics.Head.WithLabelValues(string(store.Neutron)).Set(float64(head))
	if head < neutronConfirmations || from > head-neutronConfirmations {
		return true, nil
	}
	safe := head - neutronConfirmations
	to := min(safe, from+neutronBatch-1)
	txs, err := ix.neutron.ContractTxs(ctx, from, to, ix.nd.contracts())
	if err != nil {
		return false, err
	}
	times := map[int64]time.Time{}
	ops, err := ix.nd.decode(txs, func(h int64) (time.Time, error) {
		if t, ok := times[h]; ok {
			return t, nil
		}
		t, err := ix.neutron.BlockTime(ctx, h)
		times[h] = t
		return t, err
	})
	if err != nil {
		return false, err
	}
	if err := ix.commit(ctx, store.Neutron, ops, to); err != nil {
		return false, err
	}
	return to == safe, nil
}

// next is the first block not yet indexed.
func (ix *Indexer) next(ctx context.Context, chain store.Chain, start uint64) (uint64, error) {
	c, ok, err := ix.store.Cursor(ctx, chain, Stream)
	if err != nil {
		return 0, err
	}
	if !ok {
		return start, nil
	}
	return max(c+1, start), nil
}

// commit applies a batch's writes and moves the cursor in one transaction.
func (ix *Indexer) commit(ctx context.Context, chain store.Chain, ops []op, to uint64) error {
	err := ix.store.InTx(ctx, func(w store.Writer) error {
		for _, o := range ops {
			if err := o.apply(ctx, w); err != nil {
				return fmt.Errorf("%s: %w", o.what, err)
			}
		}
		return w.AdvanceCursor(ctx, chain, Stream, to)
	})
	if err != nil {
		return err
	}
	ix.metrics.Height.WithLabelValues(string(chain)).Set(float64(to))
	slog.Debug("indexed", "chain", chain, "to", to, "writes", len(ops))
	return nil
}
