// Package ethereum fetches what the Neutron eth-light-client and inbox consume (SPEC §7):
// light-client updates from a beacon API, execution headers as RLP, and storage proofs of
// outbox commitments. Everything is checked locally before it is returned, so a lying
// endpoint costs a retry, not a failed transaction.
package ethereum

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient/gethclient"
	"github.com/ethereum/go-ethereum/ethdb"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/tessera-bridge/tessera/internal/chains/retry"
)

// SlotsPerPeriod is SLOTS_PER_EPOCH × EPOCHS_PER_SYNC_COMMITTEE_PERIOD (mainnet preset,
// which Sepolia uses).
const SlotsPerPeriod = 32 * 256

// Period is the sync-committee period of a slot.
func Period(slot uint64) uint64 { return slot / SlotsPerPeriod }

// maxBeaconBody bounds a beacon API response (a sync-committee update is about 60 KB).
const maxBeaconBody = 4 << 20

// Beacon reads the light-client endpoints of a beacon node API.
type Beacon struct {
	base   string
	http   *http.Client
	policy retry.Policy
}

// NewBeacon returns a client for the beacon API at base (no trailing path).
func NewBeacon(base string) (*Beacon, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, errors.New("beacon url: not a valid URL") // never echo it: it may hold a key
	}
	return &Beacon{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: 30 * time.Second}, policy: retry.Default}, nil
}

// Update is a light-client update in the beacon API's JSON, with the slots the relayer
// needs parsed out. Raw is what the contract takes, after StripHex.
type Update struct {
	Raw           json.RawMessage
	SignatureSlot uint64
	AttestedSlot  uint64
	FinalizedSlot uint64
	HasNext       bool // carries next_sync_committee
}

type versioned struct {
	Version string          `json:"version"`
	Data    json.RawMessage `json:"data"`
}

func parseUpdate(data json.RawMessage) (Update, error) {
	var u struct {
		Attested struct {
			Beacon struct {
				Slot string `json:"slot"`
			} `json:"beacon"`
		} `json:"attested_header"`
		Finalized struct {
			Beacon struct {
				Slot string `json:"slot"`
			} `json:"beacon"`
		} `json:"finalized_header"`
		Next          json.RawMessage `json:"next_sync_committee"`
		SignatureSlot string          `json:"signature_slot"`
	}
	if err := json.Unmarshal(data, &u); err != nil {
		return Update{}, fmt.Errorf("decode update: %w", err)
	}
	out := Update{Raw: data, HasNext: len(u.Next) > 0 && string(u.Next) != "null"}
	var err error
	if out.SignatureSlot, err = strconv.ParseUint(u.SignatureSlot, 10, 64); err != nil {
		return Update{}, fmt.Errorf("signature slot: %w", err)
	}
	if out.AttestedSlot, err = strconv.ParseUint(u.Attested.Beacon.Slot, 10, 64); err != nil {
		return Update{}, fmt.Errorf("attested slot: %w", err)
	}
	if out.FinalizedSlot, err = strconv.ParseUint(u.Finalized.Beacon.Slot, 10, 64); err != nil {
		return Update{}, fmt.Errorf("finalized slot: %w", err)
	}
	if !(out.SignatureSlot > out.AttestedSlot && out.AttestedSlot >= out.FinalizedSlot) {
		return Update{}, errors.New("update slots out of order")
	}
	return out, nil
}

// FinalityUpdate is the latest finality update (no next sync committee).
func (b *Beacon) FinalityUpdate(ctx context.Context) (Update, error) {
	var v versioned
	if err := b.get(ctx, "/eth/v1/beacon/light_client/finality_update", &v); err != nil {
		return Update{}, err
	}
	return parseUpdate(v.Data)
}

// PeriodUpdate is the best update of a sync-committee period, carrying the next committee.
func (b *Beacon) PeriodUpdate(ctx context.Context, period uint64) (Update, error) {
	var vs []versioned
	if err := b.get(ctx, fmt.Sprintf("/eth/v1/beacon/light_client/updates?start_period=%d&count=1", period), &vs); err != nil {
		return Update{}, err
	}
	if len(vs) != 1 {
		return Update{}, fmt.Errorf("beacon returned %d updates for period %d", len(vs), period)
	}
	u, err := parseUpdate(vs[0].Data)
	if err != nil {
		return Update{}, err
	}
	if !u.HasNext || Period(u.AttestedSlot) != period {
		return Update{}, fmt.Errorf("period %d update does not carry that period's next committee", period)
	}
	return u, nil
}

// Checkpoint is what an eth-light-client starts from (SPEC §7.1): the beacon chain's genesis
// and fork schedule, and the bootstrap of a finalized block. The contract checks that the
// bootstrap hashes to BlockRoot; that BlockRoot is on the real chain is the deployer's
// trust decision (weak subjectivity), so it is recorded and can be compared with any
// other beacon node.
type Checkpoint struct {
	GenesisValidatorsRoot string
	GenesisTime           string
	Forks                 []Fork
	Slot                  uint64
	BlockRoot             string
	Bootstrap             json.RawMessage
}

// Fork is one entry of the fork schedule, as the contract takes it.
type Fork struct {
	Epoch   string `json:"epoch"`
	Version string `json:"version"`
}

// FinalizedCheckpoint reads a checkpoint at the latest finalized block.
func (b *Beacon) FinalizedCheckpoint(ctx context.Context) (Checkpoint, error) {
	var genesis struct {
		Data struct {
			Time string `json:"genesis_time"`
			Root string `json:"genesis_validators_root"`
		} `json:"data"`
	}
	var forks struct {
		Data []struct {
			Epoch   string `json:"epoch"`
			Version string `json:"current_version"`
		} `json:"data"`
	}
	var head struct {
		Data struct {
			Root   string `json:"root"`
			Header struct {
				Message struct {
					Slot string `json:"slot"`
				} `json:"message"`
			} `json:"header"`
		} `json:"data"`
	}
	for path, v := range map[string]any{
		"/eth/v1/beacon/genesis":           &genesis,
		"/eth/v1/config/fork_schedule":     &forks,
		"/eth/v1/beacon/headers/finalized": &head,
	} {
		if err := b.get(ctx, path, v); err != nil {
			return Checkpoint{}, err
		}
	}
	c := Checkpoint{GenesisValidatorsRoot: genesis.Data.Root, GenesisTime: genesis.Data.Time, BlockRoot: head.Data.Root}
	var err error
	if c.Slot, err = strconv.ParseUint(head.Data.Header.Message.Slot, 10, 64); err != nil {
		return Checkpoint{}, fmt.Errorf("finalized slot: %w", err)
	}
	if _, err := hexutil.Decode(c.BlockRoot); err != nil || len(c.BlockRoot) != 66 {
		return Checkpoint{}, errors.New("beacon returned a malformed finalized block root")
	}
	for _, f := range forks.Data {
		c.Forks = append(c.Forks, Fork{Epoch: f.Epoch, Version: f.Version})
	}
	var boot versioned
	if err := b.get(ctx, "/eth/v1/beacon/light_client/bootstrap/"+c.BlockRoot, &boot); err != nil {
		return Checkpoint{}, err
	}
	c.Bootstrap = boot.Data
	return c, nil
}

// InstantiateMsg is the eth-light-client's instantiate message for this checkpoint.
func (c Checkpoint) InstantiateMsg(owner string) (json.RawMessage, error) {
	raw, err := json.Marshal(map[string]any{
		"owner": owner, "genesis_validators_root": c.GenesisValidatorsRoot, "genesis_time": c.GenesisTime,
		"fork_schedule": c.Forks, "trusted_block_root": c.BlockRoot, "bootstrap": c.Bootstrap,
	})
	if err != nil {
		return nil, err
	}
	return StripHex(raw)
}

func (b *Beacon) get(ctx context.Context, path string, v any) error {
	return retry.Do(ctx, b.policy, "beacon "+strings.SplitN(path, "?", 2)[0], func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base+path, nil)
		if err != nil {
			return retry.Permanent(err)
		}
		req.Header.Set("Accept", "application/json")
		res, err := b.http.Do(req) // #nosec G107 -- the base URL is operator configuration
		if err != nil {
			return errors.New("beacon request failed") // the error would include the URL
		}
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, maxBeaconBody))
		if err != nil {
			return fmt.Errorf("beacon read: %w", err)
		}
		switch {
		case res.StatusCode == http.StatusNotFound:
			return retry.Permanent(fmt.Errorf("beacon %s: not found", path))
		case res.StatusCode != http.StatusOK:
			return fmt.Errorf("beacon %s: status %d", path, res.StatusCode)
		}
		if err := json.Unmarshal(body, v); err != nil {
			return retry.Permanent(fmt.Errorf("beacon %s: %w", path, err))
		}
		return nil
	})
}

// StripHex removes the 0x prefix of every string in a JSON document: the beacon API
// writes hex with it, the CosmWasm HexBinary fields without (SPEC §7.2).
func StripHex(doc json.RawMessage) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("strip hex: %w", err)
	}
	return json.Marshal(strip(v))
}

func strip(v any) any {
	switch t := v.(type) {
	case string:
		return strings.TrimPrefix(t, "0x")
	case []any:
		for i := range t {
			t[i] = strip(t[i])
		}
	case map[string]any:
		for k := range t {
			t[k] = strip(t[k])
		}
	}
	return v
}

// HeaderRLP encodes an execution header and checks that it hashes to want, the
// execution block hash the light client finalized.
func HeaderRLP(h *types.Header, want common.Hash) ([]byte, error) {
	raw, err := rlp.EncodeToBytes(h)
	if err != nil {
		return nil, fmt.Errorf("rlp header: %w", err)
	}
	if got := crypto.Keccak256Hash(raw); got != want {
		return nil, fmt.Errorf("header re-encodes to %s, want %s", got, want)
	}
	return raw, nil
}

// StorageProof is eth_getProof for one slot, verified against a state root.
type StorageProof struct {
	AccountProof []hexutil.Bytes
	StorageProof []hexutil.Bytes
	Value        *big.Int
}

// ProveSlot runs eth_getProof(account, [slot], block) and verifies both proofs against
// stateRoot with go-ethereum's trie code. It returns the slot's value as proven.
func ProveSlot(ctx context.Context, rc *rpc.Client, account common.Address, slot common.Hash, block uint64, stateRoot common.Hash) (*StorageProof, error) {
	var res *gethclient.AccountResult
	err := retry.Do(ctx, retry.Default, "sepolia eth_getProof", func(ctx context.Context) error {
		var err error
		res, err = gethclient.New(rc).GetProof(ctx, account, []string{slot.Hex()}, new(big.Int).SetUint64(block))
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(res.StorageProof) != 1 {
		return nil, errors.New("eth_getProof: expected one storage proof")
	}
	acct, err := trie.VerifyProof(stateRoot, crypto.Keccak256(account.Bytes()), proofDB(res.AccountProof))
	if err != nil || acct == nil {
		return nil, fmt.Errorf("account proof does not verify against block %d: %v", block, err)
	}
	var state types.StateAccount
	if err := rlp.DecodeBytes(acct, &state); err != nil {
		return nil, fmt.Errorf("account: %w", err)
	}
	sp := res.StorageProof[0]
	val, err := trie.VerifyProof(state.Root, crypto.Keccak256(slot.Bytes()), proofDB(sp.Proof))
	if err != nil {
		return nil, fmt.Errorf("storage proof does not verify: %w", err)
	}
	value := new(big.Int)
	if val != nil {
		var b []byte
		if err := rlp.DecodeBytes(val, &b); err != nil {
			return nil, fmt.Errorf("storage value: %w", err)
		}
		value.SetBytes(b)
	}
	out := &StorageProof{Value: value}
	for _, n := range res.AccountProof {
		out.AccountProof = append(out.AccountProof, common.FromHex(n))
	}
	for _, n := range sp.Proof {
		out.StorageProof = append(out.StorageProof, common.FromHex(n))
	}
	return out, nil
}

func proofDB(nodes []string) ethdb.KeyValueReader {
	db := memorydb.New()
	for _, n := range nodes {
		b := common.FromHex(n)
		_ = db.Put(crypto.Keccak256(b), b) // memorydb.Put cannot fail
	}
	return db
}
