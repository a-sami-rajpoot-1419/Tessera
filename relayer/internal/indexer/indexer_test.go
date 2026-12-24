package indexer

import (
	"context"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/store"
)

type fakeSepolia struct {
	head  uint64
	logs  []types.Log
	calls [][2]uint64
	fail  error
}

func (f *fakeSepolia) FinalizedBlock(context.Context) (uint64, error) { return f.head, nil }
func (f *fakeSepolia) BlockTime(_ context.Context, n uint64) (time.Time, error) {
	return blockTimes(n)
}
func (f *fakeSepolia) Logs(_ context.Context, from, to uint64, _ []common.Address) ([]types.Log, error) {
	f.calls = append(f.calls, [2]uint64{from, to})
	if f.fail != nil {
		return nil, f.fail
	}
	var out []types.Log
	for _, l := range f.logs {
		if l.BlockNumber >= from && l.BlockNumber <= to {
			out = append(out, l)
		}
	}
	return out, nil
}

type fakeNeutron struct {
	head  uint64
	txs   []cosmos.Tx
	times map[int64]time.Time
	// indexLag hides the newest heights from ContractTxs, as a node whose tx indexer has
	// not caught up with its block store does.
	indexLag uint64
}

func (f *fakeNeutron) LatestHeight(context.Context) (uint64, error) { return f.head, nil }
func (f *fakeNeutron) BlockTime(_ context.Context, h int64) (time.Time, error) {
	return fixedTimes(f.times)(h)
}
func (f *fakeNeutron) ContractTxs(_ context.Context, from, to uint64, _ []string) ([]cosmos.Tx, error) {
	var out []cosmos.Tx
	for _, tx := range f.txs {
		if uint64(tx.Height)+f.indexLag > f.head {
			continue
		}
		if uint64(tx.Height) >= from && uint64(tx.Height) <= to {
			out = append(out, tx)
		}
	}
	return out, nil
}

func TestSyncSepoliaIsResumableAndAtomic(t *testing.T) {
	env, s := testStore(t)
	ctx := context.Background()
	dep := devnetDeployment(t)
	dep.Sepolia.StartBlock = 100
	c := dep.Sepolia.Contracts
	b := &logBuilder{t: t, dep: dep}
	relayer := common.HexToAddress("0x00000000000000000000000000000000000000f2")
	deposit := func(block uint64) types.Log {
		return b.log("BondManager", c.BondManager, "Deposited", block, []common.Hash{addrTopic(relayer)}, big.NewInt(1))
	}
	sep := &fakeSepolia{head: 100 + sepoliaBatch + 10, logs: []types.Log{deposit(150), deposit(100 + sepoliaBatch + 5)}}
	ix, err := New(s, dep, sep, &fakeNeutron{}, NewMetrics(prometheus.NewRegistry()))
	require.NoError(t, err)

	done, err := ix.SyncSepolia(ctx)
	require.NoError(t, err)
	require.False(t, done)
	require.Equal(t, [2]uint64{100, 100 + sepoliaBatch - 1}, sep.calls[0], "starts at the manifest's start block")
	done, err = ix.SyncSepolia(ctx)
	require.NoError(t, err)
	require.True(t, done)
	require.Equal(t, [2]uint64{100 + sepoliaBatch, sep.head}, sep.calls[1], "resumes after the cursor and stops at the finalized head")
	done, err = ix.SyncSepolia(ctx)
	require.NoError(t, err)
	require.True(t, done)
	require.Len(t, sep.calls, 2, "nothing to read when caught up")

	count := func() (n int) {
		require.NoError(t, env.Super.QueryRow(ctx, "select count(*) from tessera.bond_events").Scan(&n))
		return n
	}
	require.Equal(t, 2, count())

	// A batch that fails part-way writes nothing and leaves the cursor where it was.
	sep.head += 10
	sep.logs = append(sep.logs, deposit(sep.head-1))
	bad := deposit(sep.head)
	bad.Data = bad.Data[:5] // undecodable
	sep.logs = append(sep.logs, bad)
	_, err = ix.SyncSepolia(ctx)
	require.Error(t, err)
	require.Equal(t, 2, count())
	cur, ok, err := s.Cursor(ctx, store.Sepolia, Stream)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, sep.head-10, cur)

	// RPC failures surface as errors and change nothing.
	sep.fail = errors.New("rpc down")
	_, err = ix.SyncSepolia(ctx)
	require.ErrorContains(t, err, "rpc down")

	// A restarted indexer with a fresh decoder re-reads only the failed range.
	sep.fail = nil
	sep.logs = sep.logs[:len(sep.logs)-1]
	ix2, err := New(s, dep, sep, &fakeNeutron{}, NewMetrics(prometheus.NewRegistry()))
	require.NoError(t, err)
	done, err = ix2.SyncSepolia(ctx)
	require.NoError(t, err)
	require.True(t, done)
	require.Equal(t, [2]uint64{sep.head - 9, sep.head}, sep.calls[len(sep.calls)-1])
	require.Equal(t, 3, count())
}

func TestSyncNeutronAndReadiness(t *testing.T) {
	env, s := testStore(t)
	ctx := context.Background()
	txs, times := neutronFixtures(t)
	neu := &fakeNeutron{times: times, txs: []cosmos.Tx{txs["sent_and_burned"], txs["update"], txs["prove_execution_header"]}}
	neu.head = uint64(txs["prove_execution_header"].Height) + neutronConfirmations
	dep := devnetDeployment(t)
	sep := &fakeSepolia{head: 0}
	ix, err := New(s, dep, sep, neu, NewMetrics(prometheus.NewRegistry()))
	require.NoError(t, err)
	require.Error(t, ix.Ready(time.Minute), "not ready before the first sync")

	runCtx, cancel := context.WithCancel(ctx)
	errc := make(chan error, 1)
	go func() { errc <- ix.Run(runCtx, 10*time.Millisecond) }()
	require.Eventually(t, func() bool {
		c, _, err := s.Cursor(ctx, store.Neutron, Stream)
		return err == nil && c == neu.head-neutronConfirmations
	}, 10*time.Second, 10*time.Millisecond)
	require.NoError(t, ix.Ready(time.Minute))
	cancel()
	require.NoError(t, <-errc)

	var n int
	require.NoError(t, env.Super.QueryRow(ctx, `select (select count(*) from tessera.messages)
		+ (select count(*) from tessera.eth_updates) + (select count(*) from tessera.eth_execution_headers)`).Scan(&n))
	require.Equal(t, 3, n)
	cur, ok, err := s.Cursor(ctx, store.Neutron, Stream)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, neu.head-neutronConfirmations, cur)
}

// A transaction in the newest block is not yet in the node's tx index: the indexer must
// not move its cursor past it, or the message is never indexed.
func TestSyncNeutronWaitsForTheNodesTxIndex(t *testing.T) {
	_, s := testStore(t)
	ctx := context.Background()
	txs, times := neutronFixtures(t)
	sent := txs["sent_and_burned"]
	neu := &fakeNeutron{times: times, txs: []cosmos.Tx{sent}, head: uint64(sent.Height), indexLag: 1}
	ix, err := New(s, devnetDeployment(t), &fakeSepolia{}, neu, NewMetrics(prometheus.NewRegistry()))
	require.NoError(t, err)

	for range 5 { // the chain advances while the node's index trails it by one block
		for done := false; !done; {
			done, err = ix.SyncNeutron(ctx)
			require.NoError(t, err)
		}
		neu.head++
	}
	var pending []store.PendingMessage
	require.NoError(t, s.InTx(ctx, func(w store.Writer) error {
		pending, err = w.PendingMessages(ctx, store.Neutron, store.Position{}, store.MaxPage)
		return err
	}))
	require.Len(t, pending, 1, "the burn in the block that was the head at the first sync is indexed")
}
