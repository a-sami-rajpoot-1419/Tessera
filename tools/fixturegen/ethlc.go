package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/ethclient/gethclient"
	"github.com/ethereum/go-ethereum/ethdb"
	"github.com/ethereum/go-ethereum/ethdb/memorydb"
	"github.com/ethereum/go-ethereum/rlp"
	gethrpc "github.com/ethereum/go-ethereum/rpc"
	"github.com/ethereum/go-ethereum/trie"
)

// slotsPerPeriod is SLOTS_PER_EPOCH × EPOCHS_PER_SYNC_COMMITTEE_PERIOD (mainnet preset, used by Sepolia).
const slotsPerPeriod = 32 * 256

type versioned struct {
	Version string          `json:"version"`
	Data    json.RawMessage `json:"data"`
}

type lcHeader struct {
	Beacon             beaconHeader `json:"beacon"`
	ExecutionBlockHash string       `json:"execution_block_hash"`
}

type lcUpdate struct {
	FinalizedHeader lcHeader `json:"finalized_header"`
	SignatureSlot   string   `json:"signature_slot"`
}

// cmdEthLightClient records real Sepolia data for the Neutron eth-light-client tests
// (SPEC §7.1): a bootstrap at the finalized checkpoint of period P, the best updates of
// periods P and P+1 (a committee rotation), the latest finality update, the execution
// headers those updates finalize as RLP, and an eth_getProof at the latest one.
func cmdEthLightClient(ctx context.Context, argv []string) error {
	fs := flag.NewFlagSet("ethlc", flag.ContinueOnError)
	beacon := fs.String("beacon", "", "Sepolia beacon API URL")
	rpcURL := fs.String("rpc", "", "Sepolia execution JSON-RPC URL (must serve eth_getProof for recent blocks)")
	period := fs.Int64("period", -1, "sync-committee period P (default: the one before the current)")
	address := fs.String("address", "", "contract whose storage slot is proven")
	slot := fs.String("slot", "", "storage slot (32-byte hex)")
	out := fs.String("out", "", "output file")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *beacon == "" || *rpcURL == "" || *address == "" || *slot == "" || *out == "" {
		return errors.New("-beacon, -rpc, -address, -slot and -out are required")
	}

	var fin versioned
	if err := getInto(ctx, *beacon+"/eth/v1/beacon/light_client/finality_update", &fin); err != nil {
		return err
	}
	var latest lcUpdate
	if err := json.Unmarshal(fin.Data, &latest); err != nil {
		return fmt.Errorf("decode finality update: %w", err)
	}
	sigSlot, err := strconv.ParseInt(latest.SignatureSlot, 10, 64)
	if err != nil {
		return fmt.Errorf("signature slot: %w", err)
	}
	p := *period
	if p < 0 {
		p = sigSlot/slotsPerPeriod - 1
	}
	if p+1 != sigSlot/slotsPerPeriod {
		return fmt.Errorf("period %d: the latest finality update must be in period %d, so the fixture rotates exactly once", p, p+1)
	}

	var updates []versioned
	if err := getInto(ctx, fmt.Sprintf("%s/eth/v1/beacon/light_client/updates?start_period=%d&count=2", *beacon, p), &updates); err != nil {
		return err
	}
	if len(updates) != 2 {
		return fmt.Errorf("expected updates for periods %d and %d, got %d", p, p+1, len(updates))
	}
	var first, second lcUpdate
	if err := json.Unmarshal(updates[0].Data, &first); err != nil {
		return fmt.Errorf("decode update %d: %w", p, err)
	}
	if err := json.Unmarshal(updates[1].Data, &second); err != nil {
		return fmt.Errorf("decode update %d: %w", p+1, err)
	}

	// Bootstrap at the checkpoint the period-P update finalizes. Its root comes from the
	// beacon API independently, so the contract's own hash_tree_root is checked against it.
	bootSlot := first.FinalizedHeader.Beacon.Slot
	var hdr struct {
		Data struct {
			Root string `json:"root"`
		} `json:"data"`
	}
	if err := getInto(ctx, *beacon+"/eth/v1/beacon/headers/"+bootSlot, &hdr); err != nil {
		return err
	}
	var boot versioned
	if err := getInto(ctx, *beacon+"/eth/v1/beacon/light_client/bootstrap/"+hdr.Data.Root, &boot); err != nil {
		return err
	}
	var genesis, forks json.RawMessage
	if err := getInto(ctx, *beacon+"/eth/v1/beacon/genesis", &genesis); err != nil {
		return err
	}
	if err := getInto(ctx, *beacon+"/eth/v1/config/fork_schedule", &forks); err != nil {
		return err
	}

	ec, err := ethclient.DialContext(ctx, *rpcURL)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer ec.Close()
	var execution []map[string]any
	var latestHeader *types.Header
	for _, u := range []lcUpdate{second, latest} {
		e, h, err := executionHeader(ctx, ec, u.FinalizedHeader)
		if err != nil {
			return err
		}
		execution = append(execution, e)
		latestHeader = h
	}
	proof, err := storageProof(ctx, ec.Client(), latestHeader, *address, *slot)
	if err != nil {
		return err
	}

	return writeJSON(*out, map[string]any{
		"provenance":      provenance{Tool: Version, Source: *beacon + " " + *rpcURL, ChainID: "sepolia", Height: sigSlot, Generated: now()},
		"period":          p,
		"genesis":         genesis,
		"fork_schedule":   forks,
		"bootstrap_root":  hdr.Data.Root,
		"bootstrap":       boot,
		"updates":         updates,
		"finality_update": fin,
		"execution":       execution,
		"storage_proof":   proof,
	})
}

func getInto(ctx context.Context, u string, v any) error {
	body, err := getJSON(ctx, u)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode %s: %w", u, err)
	}
	return nil
}

// executionHeader fetches the execution header a light-client header finalizes and
// re-encodes it, checking keccak256(RLP) against the finalized execution block hash.
func executionHeader(ctx context.Context, ec *ethclient.Client, lc lcHeader) (map[string]any, *types.Header, error) {
	want := common.HexToHash(lc.ExecutionBlockHash)
	h, err := ec.HeaderByHash(ctx, want)
	if err != nil {
		return nil, nil, fmt.Errorf("header %s: %w", want.Hex(), err)
	}
	raw, err := rlp.EncodeToBytes(h)
	if err != nil {
		return nil, nil, fmt.Errorf("rlp: %w", err)
	}
	if got := crypto.Keccak256Hash(raw); got != want {
		return nil, nil, fmt.Errorf("re-encoded header hashes to %s, want %s", got.Hex(), want.Hex())
	}
	return map[string]any{
		"slot":         lc.Beacon.Slot,
		"block_hash":   want.Hex(),
		"block_number": h.Number.Uint64(),
		"state_root":   h.Root.Hex(),
		"timestamp":    h.Time,
		"rlp_header":   hx(raw),
	}, h, nil
}

// storageProof records eth_getProof at the header's block and checks both proofs
// against its state root with go-ethereum's own trie code.
func storageProof(ctx context.Context, rc *gethrpc.Client, h *types.Header, address, slot string) (map[string]any, error) {
	res, err := gethclient.New(rc).GetProof(ctx, common.HexToAddress(address), []string{slot}, h.Number)
	if err != nil {
		return nil, fmt.Errorf("eth_getProof: %w", err)
	}
	if len(res.StorageProof) != 1 {
		return nil, errors.New("expected one storage proof")
	}
	sp := res.StorageProof[0]
	if _, err := trie.VerifyProof(h.Root, crypto.Keccak256(res.Address.Bytes()), proofDB(res.AccountProof)); err != nil {
		return nil, fmt.Errorf("account proof: %w", err)
	}
	key := crypto.Keccak256(common.HexToHash(slot).Bytes())
	val, err := trie.VerifyProof(res.StorageHash, key, proofDB(sp.Proof))
	if err != nil {
		return nil, fmt.Errorf("storage proof: %w", err)
	}
	var decoded []byte
	if err := rlp.DecodeBytes(val, &decoded); err != nil {
		return nil, fmt.Errorf("storage value: %w", err)
	}
	if new(big.Int).SetBytes(decoded).Cmp(sp.Value) != 0 {
		return nil, errors.New("storage proof value differs from the RPC's value")
	}
	return map[string]any{
		"block_number":  h.Number.Uint64(),
		"address":       res.Address.Hex(),
		"slot":          slot,
		"value":         hx(sp.Value.Bytes()),
		"storage_hash":  res.StorageHash.Hex(),
		"account_proof": res.AccountProof,
		"storage_proof": sp.Proof,
	}, nil
}

// proofDB loads eth_getProof nodes (hex) into a key-value store keyed by node hash,
// the form trie.VerifyProof reads.
func proofDB(nodes []string) ethdb.KeyValueReader {
	db := memorydb.New()
	for _, n := range nodes {
		b := common.FromHex(n)
		// memorydb.Put never fails.
		_ = db.Put(crypto.Keccak256(b), b)
	}
	return db
}
