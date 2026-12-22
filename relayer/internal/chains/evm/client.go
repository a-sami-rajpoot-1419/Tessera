// Package evm reads Sepolia (or the local anvil): finalized height, logs and block times.
package evm

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/tessera-bridge/tessera/internal/chains/retry"
)

// Client is a read-only EVM RPC client with retries.
type Client struct {
	eth    *ethclient.Client
	policy retry.Policy
}

// Dial connects and checks that the endpoint serves the expected chain, so a
// misconfigured URL fails at startup instead of indexing another network.
func Dial(ctx context.Context, url string, wantChainID uint64) (*Client, error) {
	eth, err := ethclient.DialContext(ctx, url)
	if err != nil {
		// The URL may carry an API key; never echo it.
		return nil, errors.New("sepolia rpc: cannot create client")
	}
	c := &Client{eth: eth, policy: retry.Default}
	var id *big.Int
	if err := retry.Do(ctx, c.policy, "sepolia chain id", func(ctx context.Context) error {
		var err error
		id, err = eth.ChainID(ctx)
		return err
	}); err != nil {
		eth.Close()
		return nil, err
	}
	if !id.IsUint64() || id.Uint64() != wantChainID {
		eth.Close()
		return nil, fmt.Errorf("sepolia rpc serves chain %s, the deployment expects %d", id, wantChainID)
	}
	return c, nil
}

func (c *Client) Close() { c.eth.Close() }

// FinalizedBlock is the newest block the chain will not reorg. The indexer reads no further.
func (c *Client) FinalizedBlock(ctx context.Context) (uint64, error) {
	var n uint64
	err := retry.Do(ctx, c.policy, "sepolia finalized block", func(ctx context.Context) error {
		h, err := c.eth.HeaderByNumber(ctx, big.NewInt(int64(rpc.FinalizedBlockNumber)))
		if err != nil {
			return err
		}
		n = h.Number.Uint64()
		return nil
	})
	return n, err
}

// BlockTime is a block's header timestamp.
func (c *Client) BlockTime(ctx context.Context, n uint64) (time.Time, error) {
	var t time.Time
	err := retry.Do(ctx, c.policy, "sepolia block time", func(ctx context.Context) error {
		h, err := c.eth.HeaderByNumber(ctx, new(big.Int).SetUint64(n))
		if err != nil {
			return err
		}
		t = time.Unix(int64(h.Time), 0).UTC() // #nosec G115 -- block times fit in int64
		return nil
	})
	return t, err
}

// Logs returns the logs of the given contracts in [from, to], in chain order. Providers
// cap the range or the result size of eth_getLogs, so a failing range is split in two
// until it succeeds or is a single block.
func (c *Client) Logs(ctx context.Context, from, to uint64, addrs []common.Address) ([]types.Log, error) {
	var logs []types.Log
	err := retry.Do(ctx, retry.Policy{Attempts: 2, Base: c.policy.Base, Max: c.policy.Max, PerAttempt: c.policy.PerAttempt},
		"sepolia logs", func(ctx context.Context) error {
			var err error
			logs, err = c.eth.FilterLogs(ctx, ethereum.FilterQuery{
				FromBlock: new(big.Int).SetUint64(from), ToBlock: new(big.Int).SetUint64(to), Addresses: addrs,
			})
			return err
		})
	if err == nil {
		for _, l := range logs {
			if l.Removed {
				return nil, fmt.Errorf("sepolia logs: removed log in finalized range at block %d", l.BlockNumber)
			}
		}
		return logs, nil
	}
	if from == to || ctx.Err() != nil {
		return nil, err
	}
	mid := from + (to-from)/2
	left, err := c.Logs(ctx, from, mid, addrs)
	if err != nil {
		return nil, err
	}
	right, err := c.Logs(ctx, mid+1, to, addrs)
	if err != nil {
		return nil, err
	}
	return append(left, right...), nil
}
