package evm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

// feeMarket is a node whose blocks take only transactions that pay at least price, in nonce
// order. Its pool replaces one only for a tenth more, like geth's.
type feeMarket struct {
	mu    sync.Mutex
	price int64
	pool  map[uint64]*types.Transaction
	mined map[common.Hash]bool
	next  uint64 // the account's nonce
	sent  int
	fees  []int64
}

func (m *feeMarket) mine() {
	for tx := m.pool[m.next]; tx != nil && tx.GasFeeCap().Int64() >= m.price; tx = m.pool[m.next] {
		m.mined[tx.Hash()] = true
		m.next++
	}
}

func (m *feeMarket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage   `json:"id"`
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	m.mu.Lock()
	defer m.mu.Unlock()
	var result any
	failure := ""
	switch req.Method {
	case "eth_chainId":
		result = hexutil.Uint64(31337)
	case "eth_getBlockByNumber":
		result = &types.Header{Number: big.NewInt(9), Difficulty: new(big.Int), BaseFee: big.NewInt(40)}
	case "eth_maxPriorityFeePerGas":
		result = hexutil.Uint64(20)
	case "eth_estimateGas":
		result = hexutil.Uint64(100_000)
	case "eth_getTransactionCount":
		result = hexutil.Uint64(m.next) // a node that keeps no pool: "pending" is "latest"
	case "eth_sendRawTransaction":
		var raw hexutil.Bytes
		_ = json.Unmarshal(req.Params[0], &raw)
		tx := new(types.Transaction)
		if err := tx.UnmarshalBinary(raw); err != nil {
			failure = err.Error()
			break
		}
		if old := m.pool[tx.Nonce()]; old != nil && tx.GasFeeCap().Int64()*10 < old.GasFeeCap().Int64()*11 {
			failure = "replacement transaction underpriced"
			break
		}
		m.pool[tx.Nonce()] = tx
		m.sent++
		m.fees = append(m.fees, tx.GasFeeCap().Int64())
		m.mine()
		result = tx.Hash()
	case "eth_getTransactionReceipt":
		var h common.Hash
		_ = json.Unmarshal(req.Params[0], &h)
		if m.mined[h] {
			result = &types.Receipt{Status: types.ReceiptStatusSuccessful, TxHash: h, BlockNumber: big.NewInt(9), Logs: []*types.Log{}}
		}
	default:
		failure = "method not found: " + req.Method
	}
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}
	if failure != "" {
		delete(out, "result")
		out["error"] = map[string]any{"code": -32000, "message": failure}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func market(t *testing.T, price int64) (*feeMarket, *Sender) {
	t.Helper()
	m := &feeMarket{price: price, pool: map[uint64]*types.Transaction{}, mined: map[common.Hash]bool{}}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	c, err := Dial(t.Context(), srv.URL, 31337)
	require.NoError(t, err)
	t.Cleanup(c.Close)
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	s, err := c.NewSender(hex.EncodeToString(crypto.FromECDSA(key)))
	require.NoError(t, err)
	s.bumpAfter = 10 * time.Millisecond
	return m, s
}

func finalize(ctx context.Context, s *Sender, id byte) (*types.Receipt, error) {
	return s.Send(ctx, common.Address{1}, contracts.MustABI(contracts.TendermintLightClient), nil, "finalize", [32]byte{id})
}

func TestSenderRaisesTheFeeUntilMined(t *testing.T) {
	m, s := market(t, 150) // the first version offers 2×40+20 = 100
	r, err := finalize(t.Context(), s, 1)
	require.NoError(t, err)
	require.Equal(t, m.pool[0].Hash(), r.TxHash, "the receipt is of the version that was mined")
	require.Equal(t, []int64{100, 126, 158}, m.fees)
	require.Equal(t, uint64(1), m.next, "every version had the same nonce")
	require.Empty(t, s.inflight)
}

func TestSenderFreesATransactionAnEarlierCallGaveUpOn(t *testing.T) {
	m, s := market(t, 110)
	s.bumpAfter = time.Hour
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := finalize(short, s, 1)
	require.ErrorContains(t, err, "not mined")

	m.mu.Lock()
	m.price = 100 // enough for a new transaction, but the stuck one is still ahead of it
	m.pool[0] = nil
	m.mu.Unlock()
	s.bumpAfter = 0
	_, err = finalize(t.Context(), s, 2)
	require.NoError(t, err)
	require.Equal(t, uint64(2), m.next, "both were mined")
}
