// Package cosmos talks to Neutron through CometBFT RPC: heights, block times, signed
// headers and validator sets, proofs, contract queries, contract transactions, and
// broadcasting. CometBFT blocks are final once committed.
package cosmos

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	rpcclient "github.com/cometbft/cometbft/rpc/client"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	"github.com/cometbft/cometbft/types"
	"github.com/tessera-bridge/tessera/internal/chains/retry"
	"google.golang.org/protobuf/encoding/protowire"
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
	Gas    int64 // gas used; set by WaitTx
	Events []Event
}

// Client is a CometBFT RPC client with retries on reads.
type Client struct {
	rpc     *rpchttp.HTTP
	chainID string
	policy  retry.Policy
}

// maxPerPage is CometBFT's page size limit for tx_search.
const maxPerPage = 100

// Dial connects and checks the chain ID, so a misconfigured URL fails at startup.
func Dial(ctx context.Context, url, wantChainID string) (*Client, error) {
	h, err := rpchttp.New(url, "/websocket")
	if err != nil {
		return nil, errors.New("neutron rpc: cannot create client") // never echo the URL
	}
	c := &Client{rpc: h, chainID: wantChainID, policy: retry.Default}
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

// ChainID is the chain the client was dialed for.
func (c *Client) ChainID() string { return c.chainID }

// SignedHeader returns the header at height with the commit that signed it.
func (c *Client) SignedHeader(ctx context.Context, height int64) (*types.SignedHeader, error) {
	var sh *types.SignedHeader
	err := retry.Do(ctx, c.policy, "neutron commit", func(ctx context.Context) error {
		res, err := c.rpc.Commit(ctx, &height)
		if err != nil {
			return err
		}
		sh = &res.SignedHeader
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := sh.ValidateBasic(c.chainID); err != nil {
		return nil, fmt.Errorf("neutron commit %d: %w", height, err)
	}
	return sh, nil
}

// ValidatorSet returns the validator set at height, in canonical order.
func (c *Client) ValidatorSet(ctx context.Context, height int64) (*types.ValidatorSet, error) {
	var vals []*types.Validator
	err := retry.Do(ctx, c.policy, "neutron validators", func(ctx context.Context) error {
		vals = vals[:0]
		perPage := maxPerPage
		for page := 1; ; page++ {
			p := page
			r, err := c.rpc.Validators(ctx, &height, &p, &perPage)
			if err != nil {
				return err
			}
			vals = append(vals, r.Validators...)
			if len(vals) >= r.Total || len(r.Validators) == 0 {
				return nil
			}
		}
	})
	if err != nil {
		return nil, err
	}
	set := types.NewValidatorSet(vals)
	if err := set.ValidateBasic(); err != nil {
		return nil, fmt.Errorf("neutron validators %d: %w", height, err)
	}
	return set, nil
}

// ABCIQuery runs an ABCI query; height 0 means latest. A non-zero response code is an error.
func (c *Client) ABCIQuery(ctx context.Context, path string, data []byte, height int64, prove bool) (*abci.ResponseQuery, error) {
	var res *abci.ResponseQuery
	err := retry.Do(ctx, c.policy, "neutron abci_query "+path, func(ctx context.Context) error {
		r, err := c.rpc.ABCIQueryWithOptions(ctx, path, data, rpcclient.ABCIQueryOptions{Height: height, Prove: prove})
		if err != nil {
			return err
		}
		res = &r.Response
		return nil
	})
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		return nil, &QueryError{Path: path, Code: res.Code, Log: res.Log}
	}
	return res, nil
}

// QueryError is a failed ABCI query (for example a contract error from a smart query).
type QueryError struct {
	Path string
	Code uint32
	Log  string
}

func (e *QueryError) Error() string {
	return fmt.Sprintf("neutron query %s: code %d: %s", e.Path, e.Code, e.Log)
}

// SmartQuery runs a CosmWasm smart query and returns the contract's JSON response.
func (c *Client) SmartQuery(ctx context.Context, contract string, msg []byte) ([]byte, error) {
	var req []byte
	req = protowire.AppendTag(req, 1, protowire.BytesType)
	req = protowire.AppendString(req, contract)
	req = protowire.AppendTag(req, 2, protowire.BytesType)
	req = protowire.AppendBytes(req, msg)
	res, err := c.ABCIQuery(ctx, "/cosmwasm.wasm.v1.Query/SmartContractState", req, 0, false)
	if err != nil {
		return nil, err
	}
	data, err := protoField(res.Value, 1)
	if err != nil {
		return nil, fmt.Errorf("smart query response: %w", err)
	}
	return data, nil
}

// BroadcastTxSync submits a signed transaction and returns its hash once the mempool
// accepted it. It does not wait for inclusion: see WaitTx.
func (c *Client) BroadcastTxSync(ctx context.Context, tx []byte) ([32]byte, error) {
	var hash [32]byte
	res, err := c.rpc.BroadcastTxSync(ctx, tx)
	if err != nil {
		return hash, fmt.Errorf("neutron broadcast: %w", err)
	}
	if res.Code != 0 {
		return hash, fmt.Errorf("neutron broadcast rejected: code %d: %s", res.Code, res.Log)
	}
	copy(hash[:], res.Hash)
	return hash, nil
}

// WaitTx polls until the transaction is in a block, then returns it. A failed transaction
// (non-zero code) is returned as an error that includes its log.
func (c *Client) WaitTx(ctx context.Context, hash [32]byte, timeout time.Duration) (Tx, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		res, err := c.rpc.Tx(ctx, hash[:], false)
		if err == nil {
			tx := Tx{Hash: hash, Height: res.Height, Index: res.Index, Code: res.TxResult.Code, Gas: res.TxResult.GasUsed}
			for _, e := range res.TxResult.Events {
				ev := Event{Type: e.Type}
				for _, a := range e.Attributes {
					ev.Attributes = append(ev.Attributes, Attr{Key: a.Key, Value: a.Value})
				}
				tx.Events = append(tx.Events, ev)
			}
			if tx.Code != 0 {
				return tx, fmt.Errorf("neutron tx %X failed: code %d: %s", hash, tx.Code, res.TxResult.Log)
			}
			return tx, nil
		}
		select {
		case <-ctx.Done():
			return Tx{}, fmt.Errorf("neutron tx %X not included: %w", hash, ctx.Err())
		case <-t.C:
		}
	}
}

// protoField returns the first length-delimited field num of a protobuf message.
func protoField(b []byte, num protowire.Number) ([]byte, error) {
	for len(b) > 0 {
		n, typ, l := protowire.ConsumeTag(b)
		if l < 0 {
			return nil, protowire.ParseError(l)
		}
		b = b[l:]
		if typ == protowire.BytesType {
			v, l := protowire.ConsumeBytes(b)
			if l < 0 {
				return nil, protowire.ParseError(l)
			}
			if n == num {
				return v, nil
			}
			b = b[l:]
			continue
		}
		l = protowire.ConsumeFieldValue(n, typ, b)
		if l < 0 {
			return nil, protowire.ParseError(l)
		}
		b = b[l:]
	}
	return nil, fmt.Errorf("field %d not present", num)
}
