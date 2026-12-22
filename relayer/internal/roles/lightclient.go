package roles

import (
	"context"
	"fmt"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

// tmClient reads TendermintLightClient on Sepolia.
type tmClient struct {
	sep  *evm.Client
	addr common.Address
	abi  abi.ABI
}

func newTMClient(sep *evm.Client, addr common.Address) *tmClient {
	return &tmClient{sep: sep, addr: addr, abi: contracts.MustABI(contracts.TendermintLightClient)}
}

func (c *tmClient) call(ctx context.Context, method string, args ...any) (any, error) {
	out, err := c.sep.Call(ctx, c.addr, c.abi, method, args...)
	if err != nil {
		return nil, fmt.Errorf("light client %s: %w", method, err)
	}
	if len(out) != 1 {
		return nil, fmt.Errorf("light client %s: %d outputs", method, len(out))
	}
	return out[0], nil
}

func callAs[T any](ctx context.Context, c *tmClient, method string, args ...any) (T, error) {
	var zero T
	v, err := c.call(ctx, method, args...)
	if err != nil {
		return zero, err
	}
	out, err := contracts.Convert[T](v)
	if err != nil {
		return zero, fmt.Errorf("light client %s: %w", method, err)
	}
	return out, nil
}

func (c *tmClient) latestHeight(ctx context.Context) (uint64, error) {
	return callAs[uint64](ctx, c, "latestHeight")
}

func (c *tmClient) frozen(ctx context.Context) (bool, error) {
	return callAs[bool](ctx, c, "frozen")
}

func (c *tmClient) consensusState(ctx context.Context, height uint64) (contracts.ConsensusState, error) {
	return callAs[contracts.ConsensusState](ctx, c, "consensusState", height)
}

func (c *tmClient) pendingHeader(ctx context.Context, id [32]byte) (contracts.PendingHeader, error) {
	return callAs[contracts.PendingHeader](ctx, c, "pendingHeader", id)
}

func (c *tmClient) seconds(ctx context.Context, method string) (time.Duration, error) {
	s, err := callAs[uint64](ctx, c, method)
	if err != nil {
		return 0, err
	}
	if s > uint64(1<<62)/uint64(time.Second) {
		return 0, fmt.Errorf("light client %s: %d seconds out of range", method, s)
	}
	return time.Duration(s) * time.Second, nil
}

func (c *tmClient) bonds(ctx context.Context) (common.Address, error) {
	return callAs[common.Address](ctx, c, "bonds")
}

// bondReader reads BondManager.
type bondReader struct {
	sep  *evm.Client
	addr common.Address
	abi  abi.ABI
}

func (b *bondReader) value(ctx context.Context, method string, args ...any) (*big.Int, error) {
	out, err := b.sep.Call(ctx, b.addr, b.abi, method, args...)
	if err != nil {
		return nil, fmt.Errorf("bond manager %s: %w", method, err)
	}
	v, ok := out[0].(*big.Int)
	if !ok {
		return nil, fmt.Errorf("bond manager %s: unexpected output", method)
	}
	return v, nil
}

// stateTime is a consensus state's header time.
func stateTime(s contracts.ConsensusState) time.Time {
	return time.Unix(0, int64(s.TimestampNs)).UTC() // #nosec G115 -- ns since 1970 fit until 2262
}
