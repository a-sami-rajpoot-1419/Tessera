// Package cosmos reads Neutron through CometBFT RPC: latest height, block times and the
// transactions that touched given contracts. CometBFT blocks are final once committed.
package cosmos

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	"github.com/tessera-bridge/tessera/internal/chains/retry"
)

// Attr is one event attribute.
type Attr struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Event is one ABCI event of a transaction.
type Event struct {
	Type       string `json:"type"`
	Attributes []Attr `json:"attributes"`
}

// Get returns the first value of key, and whether it was present.
func (e Event) Get(key string) (string, bool) {
	for _, a := range e.Attributes {
		if a.Key == key {
			return a.Value, true
		}
	}
	return "", false
}

// Tx is a committed transaction and its events.
type Tx struct {
	Hash   [32]byte
	Height int64
	Index  uint32
	Code   uint32
	Events []Event
}

// Client is a read-only CometBFT RPC client with retries.
type Client struct {
	rpc    *rpchttp.HTTP
	policy retry.Policy
}

// maxPerPage is CometBFT's page size limit for tx_search.
const maxPerPage = 100

// Dial connects and checks the chain ID, so a misconfigured URL fails at startup.
func Dial(ctx context.Context, url, wantChainID string) (*Client, error) {
	h, err := rpchttp.New(url, "/websocket")
	if err != nil {
		return nil, errors.New("neutron rpc: cannot create client") // never echo the URL
	}
	c := &Client{rpc: h, policy: retry.Default}
	var network string
	if err := retry.Do(ctx, c.policy, "neutron status", func(ctx context.Context) error {
		st, err := h.Status(ctx)
		if err != nil {
			return err
		}
		network = st.NodeInfo.Network
		return nil
	}); err != nil {
		return nil, err
	}
	if network != wantChainID {
		return nil, fmt.Errorf("neutron rpc serves chain %q, the deployment expects %q", network, wantChainID)
	}
	return c, nil
}

// LatestHeight is the newest committed height.
func (c *Client) LatestHeight(ctx context.Context) (uint64, error) {
	var n int64
	err := retry.Do(ctx, c.policy, "neutron latest height", func(ctx context.Context) error {
		st, err := c.rpc.Status(ctx)
		if err != nil {
			return err
		}
		n = st.SyncInfo.LatestBlockHeight
		return nil
	})
	if n < 0 {
		return 0, fmt.Errorf("neutron latest height is negative: %d", n)
	}
	return uint64(n), err
}

// BlockTime is a block's header time.
func (c *Client) BlockTime(ctx context.Context, height int64) (time.Time, error) {
	var t time.Time
	err := retry.Do(ctx, c.policy, "neutron block time", func(ctx context.Context) error {
		h, err := c.rpc.Header(ctx, &height)
		if err != nil {
			return err
		}
		t = h.Header.Time.UTC()
		return nil
	})
	return t, err
}

// ContractTxs returns the successful transactions in [from, to] that executed any of the
// given contracts, deduplicated and in chain order (height, then index in block).
func (c *Client) ContractTxs(ctx context.Context, from, to uint64, contracts []string) ([]Tx, error) {
	seen := map[[32]byte]bool{}
	var out []Tx
	for _, contract := range contracts {
		// The contract address is bech32 (validated by the deployment manifest), so it
		// cannot break out of the quoted query value.
		query := fmt.Sprintf("execute._contract_address='%s' AND tx.height>=%d AND tx.height<=%d", contract, from, to)
		for page := 1; ; page++ {
			var batch []Tx
			var total int
			err := retry.Do(ctx, c.policy, "neutron tx_search", func(ctx context.Context) error {
				p, per := page, maxPerPage
				res, err := c.rpc.TxSearch(ctx, query, false, &p, &per, "asc")
				if err != nil {
					return err
				}
				total, batch = res.TotalCount, batch[:0]
				for _, r := range res.Txs {
					if len(r.Hash) != 32 {
						return retry.Permanent(fmt.Errorf("tx hash is %d bytes", len(r.Hash)))
					}
					tx := Tx{Height: r.Height, Index: r.Index, Code: r.TxResult.Code}
					copy(tx.Hash[:], r.Hash)
					for _, e := range r.TxResult.Events {
						ev := Event{Type: e.Type}
						for _, a := range e.Attributes {
							ev.Attributes = append(ev.Attributes, Attr{Key: a.Key, Value: a.Value})
						}
						tx.Events = append(tx.Events, ev)
					}
					batch = append(batch, tx)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			for _, tx := range batch {
				if tx.Code == 0 && !seen[tx.Hash] {
					seen[tx.Hash] = true
					out = append(out, tx)
				}
			}
			if page*maxPerPage >= total || len(batch) == 0 {
				break
			}
		}
	}
	slices.SortFunc(out, func(a, b Tx) int {
		if a.Height != b.Height {
			return int(a.Height - b.Height)
		}
		return int(a.Index) - int(b.Index)
	})
	return out, nil
}
