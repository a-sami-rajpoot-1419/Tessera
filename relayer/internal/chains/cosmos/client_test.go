package cosmos

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Contracts deployed on the local devnet (make devnet-up + the contract deploys).
const (
	devnetOutbox     = "neutron1hzz0s0ucrhdp6tue2lxk3c03nj6f60qy463we7lgx0wudd72ctmsw8xeng"
	devnetBridgeMint = "neutron19h0d6k4mtxw5qjr0aretjy9kwyem0hxclf88ka2uwjn47e90mqrqugwanh"
	devnetEthClient  = "neutron16sxavw8h0uqe565e5t7f9t72dxh8cr8d6ca8mq5xt9nn3djwy5ksrw3uag"
)

// TestDevnet runs against a live local Neutron devnet when TESSERA_DEVNET_NEUTRON_RPC
// is set (for example http://127.0.0.1:26657); it is skipped otherwise.
func TestDevnet(t *testing.T) {
	url := os.Getenv("TESSERA_DEVNET_NEUTRON_RPC")
	if url == "" {
		t.Skip("TESSERA_DEVNET_NEUTRON_RPC not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	_, err := Dial(ctx, url, "pion-1")
	require.ErrorContains(t, err, "chain")
	c, err := Dial(ctx, url, "tessera-local-1")
	require.NoError(t, err)

	head, err := c.LatestHeight(ctx)
	require.NoError(t, err)
	require.Positive(t, head)
	bt, err := c.BlockTime(ctx, int64(head))
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), bt, 10*time.Minute)

	txs, err := c.ContractTxs(ctx, 1, head, []string{devnetOutbox, devnetBridgeMint, devnetEthClient})
	require.NoError(t, err)
	require.NotEmpty(t, txs)
	seen := map[[32]byte]bool{}
	for i, tx := range txs {
		require.Zero(t, tx.Code)
		require.False(t, seen[tx.Hash], "deduplicated across contracts")
		seen[tx.Hash] = true
		if i > 0 {
			p := txs[i-1]
			require.True(t, p.Height < tx.Height || (p.Height == tx.Height && p.Index < tx.Index), "chain order")
		}
	}
	// The fixture's send+burn transaction (height 4692) is among them.
	found := false
	for _, tx := range txs {
		if tx.Height == 4692 {
			found = true
		}
	}
	require.True(t, found)
}
