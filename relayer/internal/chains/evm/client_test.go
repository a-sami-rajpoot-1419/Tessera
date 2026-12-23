package evm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/chains/retry"
)

// fakeRPC answers eth_chainId and eth_getLogs like a provider that refuses log ranges
// wider than maxRange blocks; each block in [1, 1000] holds one log.
type fakeRPC struct {
	maxRange uint64
	down     bool
	calls    atomic.Int64
	removed  uint64 // a block whose log is marked removed
	behind   int64  // how many eth_getLogs calls hit a node that lacks the newest block
}

func (f *fakeRPC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage   `json:"id"`
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	reply := func(result any, rpcErr string) {
		out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if rpcErr != "" {
			out["error"] = map[string]any{"code": -32005, "message": rpcErr}
		} else {
			out["result"] = result
		}
		_ = json.NewEncoder(w).Encode(out)
	}
	switch req.Method {
	case "eth_chainId":
		reply("0x7a69", "")
	case "eth_getLogs":
		f.calls.Add(1)
		if f.down {
			reply(nil, "service unavailable")
			return
		}
		if f.calls.Load() <= f.behind {
			reply(nil, "block range extends beyond current head block: requested 10, head 9")
			return
		}
		var q struct{ FromBlock, ToBlock string }
		_ = json.Unmarshal(req.Params[0], &q)
		from, _ := strconv.ParseUint(strings.TrimPrefix(q.FromBlock, "0x"), 16, 64)
		to, _ := strconv.ParseUint(strings.TrimPrefix(q.ToBlock, "0x"), 16, 64)
		if to-from+1 > f.maxRange {
			reply(nil, fmt.Sprintf("query exceeds max block range %d", f.maxRange))
			return
		}
		logs := []map[string]any{}
		for b := from; b <= to; b++ {
			logs = append(logs, map[string]any{
				"address": "0x00000000000000000000000000000000000000a1", "topics": []string{common.Hash{1}.Hex()},
				"data": "0x", "blockNumber": fmt.Sprintf("0x%x", b), "transactionHash": common.BigToHash(common.Big1).Hex(),
				"transactionIndex": "0x0", "blockHash": common.Hash{2}.Hex(), "logIndex": "0x0", "removed": b == f.removed,
			})
		}
		reply(logs, "")
	default:
		reply(nil, "method not found")
	}
}

func dialFake(t *testing.T, f *fakeRPC) *Client {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := Dial(context.Background(), srv.URL, 31337)
	require.NoError(t, err)
	c.policy = retry.Policy{Attempts: 2, Base: time.Millisecond, Max: time.Millisecond, PerAttempt: time.Second}
	t.Cleanup(c.Close)
	return c
}

func TestLogsSplitsRangesTheProviderRefuses(t *testing.T) {
	f := &fakeRPC{maxRange: 100}
	c := dialFake(t, f)
	logs, err := c.Logs(context.Background(), 1, 1000, nil)
	require.NoError(t, err)
	require.Len(t, logs, 1000)
	for i, l := range logs {
		require.Equal(t, uint64(i+1), l.BlockNumber, "chain order, no gaps or duplicates")
	}
}

func TestLogsGivesUpQuicklyWhenTheProviderIsDown(t *testing.T) {
	f := &fakeRPC{maxRange: 100, down: true}
	c := dialFake(t, f)
	_, err := c.Logs(context.Background(), 1, 1000, nil)
	require.ErrorContains(t, err, "service unavailable")
	// Depth-first: one failing path to a single block, two attempts per level.
	require.LessOrEqual(t, f.calls.Load(), int64(2*11))
}

func TestLogsRefusesRemovedLogs(t *testing.T) {
	f := &fakeRPC{maxRange: 1000, removed: 7}
	c := dialFake(t, f)
	_, err := c.Logs(context.Background(), 1, 10, nil)
	require.ErrorContains(t, err, "removed log")
}

func TestFilterLogsWaitsForANodeThatIsBehind(t *testing.T) {
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	c := dialFake(t, &fakeRPC{maxRange: 1000, behind: 1})
	logs, err := c.FilterLogs(context.Background(), ethereum.FilterQuery{FromBlock: big.NewInt(1), ToBlock: big.NewInt(10)})
	require.NoError(t, err)
	require.Len(t, logs, 10, "the whole range, including the newest block")
	require.Empty(t, out.String(), "expected on a public endpoint, so no warning")
}

func TestDialChecksTheChainWithoutEchoingTheURL(t *testing.T) {
	srv := httptest.NewServer(&fakeRPC{})
	t.Cleanup(srv.Close)
	_, err := Dial(context.Background(), srv.URL+"/v2/sEcReT", 11155111)
	require.ErrorContains(t, err, "serves chain 31337")
	require.NotContains(t, err.Error(), "sEcReT")
}
