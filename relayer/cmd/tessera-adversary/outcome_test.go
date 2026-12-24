package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

// The node answers with no event at first, as one that has not seen the submission would.
func TestOutcomeComesFromTheLightClientsEvent(t *testing.T) {
	lc, id := common.Address{0xc1}, common.Hash{7}
	for name, want := range map[string]string{"HeaderRejected": "", "HeaderFinalized": "no watcher challenged it", "": "still pending"} {
		asked := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var result any = "0x7a69"
			if req.Method == "eth_getLogs" {
				asked++
				logs := []*types.Log{}
				if asked > 1 && name != "" {
					ev := contracts.MustABI(contracts.TendermintLightClient).Events[name]
					logs = append(logs, &types.Log{Address: lc, Topics: []common.Hash{ev.ID, id}, Data: []byte{}})
				}
				result = logs
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}))
		c, err := evm.Dial(t.Context(), srv.URL, 31337)
		require.NoError(t, err)
		err = awaitOutcome(t.Context(), c, lc, id, 9, 1, 3*time.Second)
		if want == "" {
			require.NoError(t, err, name)
		} else {
			require.ErrorContains(t, err, want, name)
		}
		require.Greater(t, asked, 1, "one empty answer settles nothing")
		c.Close()
		srv.Close()
	}
}
