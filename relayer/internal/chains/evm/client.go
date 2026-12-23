// Package evm talks to Sepolia (or the local anvil): heights, logs, block times, contract
// views, and transactions from a relayer key.
package evm

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/tessera-bridge/tessera/internal/chains/retry"
)

// Client is an EVM RPC client with retries on reads.
type Client struct {
	eth     *ethclient.Client
	chainID *big.Int
	policy  retry.Policy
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
	c.chainID = id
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

// LatestBlock is the newest block number (not final; the watcher reacts within W).
func (c *Client) LatestBlock(ctx context.Context) (uint64, error) {
	var n uint64
	err := retry.Do(ctx, c.policy, "sepolia block number", func(ctx context.Context) error {
		var err error
		n, err = c.eth.BlockNumber(ctx)
		return err
	})
	return n, err
}

// LatestTime is the newest block's timestamp: the chain's notion of "now" for deadlines.
func (c *Client) LatestTime(ctx context.Context) (time.Time, error) {
	var t time.Time
	err := retry.Do(ctx, c.policy, "sepolia latest header", func(ctx context.Context) error {
		h, err := c.eth.HeaderByNumber(ctx, nil)
		if err != nil {
			return err
		}
		t = time.Unix(int64(h.Time), 0).UTC() // #nosec G115 -- block times fit in int64
		return nil
	})
	return t, err
}

// FilterLogs returns logs matching q (one attempt per retry; no range splitting).
func (c *Client) FilterLogs(ctx context.Context, q ethereum.FilterQuery) ([]types.Log, error) {
	var logs []types.Log
	err := retry.Do(ctx, c.policy, "sepolia filter logs", func(ctx context.Context) error {
		var err error
		logs, err = c.eth.FilterLogs(ctx, q)
		if behindHead(err) {
			return retry.Expected(err)
		}
		return err
	})
	return logs, err
}

// behindHead reports a node that has not seen the newest block yet. A public endpoint is many
// nodes, so the one asked for logs can trail the one that named the head by a block. The
// range is not shortened to what that node has: the caller would take the rest as scanned.
func behindHead(err error) bool {
	return err != nil && strings.Contains(err.Error(), "beyond current head block")
}

// HeaderByHash returns a block header by hash.
func (c *Client) HeaderByHash(ctx context.Context, h common.Hash) (*types.Header, error) {
	var out *types.Header
	err := retry.Do(ctx, c.policy, "sepolia header by hash", func(ctx context.Context) error {
		var err error
		out, err = c.eth.HeaderByHash(ctx, h)
		return err
	})
	return out, err
}

// RPC exposes the underlying JSON-RPC client for calls go-ethereum's ethclient lacks
// (eth_getProof through gethclient).
func (c *Client) RPC() *rpc.Client { return c.eth.Client() }
