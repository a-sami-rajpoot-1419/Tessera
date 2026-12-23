package ethereum

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/rpc"
)

// Real Sepolia data recorded by tools/fixturegen ethlc; the eth-light-client contract
// tests accept the same file, so agreeing with it means agreeing with the contract.
const fixturePath = "../../../contracts-cosmwasm/contracts/eth-light-client/tests/fixtures/sepolia.json"

type fixture struct {
	Period         uint64 `json:"period"`
	Updates        []versioned
	FinalityUpdate versioned `json:"finality_update"`
	Execution      []struct {
		Slot        string `json:"slot"`
		BlockHash   string `json:"block_hash"`
		BlockNumber uint64 `json:"block_number"`
		StateRoot   string `json:"state_root"`
		RLPHeader   string `json:"rlp_header"`
	} `json:"execution"`
	StorageProof struct {
		BlockNumber  uint64   `json:"block_number"`
		Address      string   `json:"address"`
		Slot         string   `json:"slot"`
		Value        string   `json:"value"`
		StorageHash  string   `json:"storage_hash"`
		AccountProof []string `json:"account_proof"`
		StorageProof []string `json:"storage_proof"`
	} `json:"storage_proof"`
}

func load(t *testing.T) fixture {
	t.Helper()
	raw, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestBeaconUpdatesFromARealNode(t *testing.T) {
	f := load(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/eth/v1/beacon/light_client/finality_update":
			_ = json.NewEncoder(w).Encode(f.FinalityUpdate)
		case r.URL.Path == "/eth/v1/beacon/light_client/updates" && r.URL.Query().Get("count") == "1":
			i := map[string]int{"1445": 0, "1446": 1}[r.URL.Query().Get("start_period")]
			_ = json.NewEncoder(w).Encode([]versioned{f.Updates[i]})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b, err := NewBeacon(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	fin, err := b.FinalityUpdate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fin.HasNext || fin.SignatureSlot != 11848969 || Period(fin.SignatureSlot) != f.Period+1 {
		t.Fatalf("finality update %+v", fin)
	}
	u, err := b.PeriodUpdate(ctx, f.Period)
	if err != nil {
		t.Fatal(err)
	}
	if !u.HasNext || Period(u.AttestedSlot) != f.Period {
		t.Fatalf("period update %+v", u)
	}
	// The beacon's best update of period P+1 is not one of period P: refused.
	if _, err := b.PeriodUpdate(ctx, 7); err == nil {
		t.Fatal("an update of another period was accepted")
	}
	stripped, err := StripHex(u.Raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stripped), `"0x`) || !strings.Contains(string(stripped), `"signature_slot":"`) {
		t.Fatalf("stripped update still has 0x or lost its decimal strings")
	}
}

func TestHeaderRLPReproducesTheFinalizedHash(t *testing.T) {
	for _, e := range load(t).Execution {
		var h types.Header
		if err := rlp.DecodeBytes(common.FromHex(e.RLPHeader), &h); err != nil {
			t.Fatal(err)
		}
		raw, err := HeaderRLP(&h, common.HexToHash(e.BlockHash))
		if err != nil {
			t.Fatal(err)
		}
		if crypto.Keccak256Hash(raw) != common.HexToHash(e.BlockHash) {
			t.Fatal("hash differs")
		}
		if _, err := HeaderRLP(&h, common.Hash{1}); err == nil {
			t.Fatal("a header for another hash was accepted")
		}
	}
}

// proofServer serves the recorded eth_getProof result, tampered by edit.
func proofServer(t *testing.T, f fixture, edit func(map[string]any)) *rpc.Client {
	t.Helper()
	sp := f.StorageProof
	result := map[string]any{
		"address": sp.Address, "accountProof": sp.AccountProof, "balance": "0x0", "codeHash": "0x" + strings.Repeat("00", 32),
		"nonce": "0x0", "storageHash": sp.StorageHash,
		"storageProof": []map[string]any{{"key": sp.Slot, "value": sp.Value, "proof": sp.StorageProof}},
	}
	if edit != nil {
		edit(result)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(body, &req)
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	c, err := rpc.Dial(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestProveSlotVerifiesAgainstTheStateRoot(t *testing.T) {
	f := load(t)
	var root common.Hash
	for _, e := range f.Execution {
		if e.BlockNumber == f.StorageProof.BlockNumber {
			root = common.HexToHash(e.StateRoot)
		}
	}
	addr, slot := common.HexToAddress(f.StorageProof.Address), common.HexToHash(f.StorageProof.Slot)
	ctx := context.Background()

	p, err := ProveSlot(ctx, proofServer(t, f, nil), addr, slot, f.StorageProof.BlockNumber, root)
	if err != nil {
		t.Fatal(err)
	}
	if common.BigToHash(p.Value) != common.HexToHash(f.StorageProof.Value) || len(p.AccountProof) == 0 {
		t.Fatalf("value %x", p.Value)
	}
	if _, err := ProveSlot(ctx, proofServer(t, f, nil), addr, slot, f.StorageProof.BlockNumber, common.Hash{1}); err == nil {
		t.Fatal("proof accepted against another state root")
	}
	tampered := func(m map[string]any) {
		sp := m["storageProof"].([]map[string]any)[0]
		nodes := append([]string{}, f.StorageProof.StorageProof...)
		nodes[len(nodes)-1] = nodes[len(nodes)-1][:len(nodes[len(nodes)-1])-2] + "00"
		sp["proof"] = nodes
	}
	if _, err := ProveSlot(ctx, proofServer(t, f, tampered), addr, slot, f.StorageProof.BlockNumber, root); err == nil {
		t.Fatal("tampered storage proof accepted")
	}
}

func TestFinalizedCheckpointBuildsTheInstantiateMsg(t *testing.T) {
	root := "0x" + strings.Repeat("ab", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := map[string]string{
			"/eth/v1/beacon/genesis":                        `{"data":{"genesis_time":"1655733600","genesis_validators_root":"0xd8ea"}}`,
			"/eth/v1/config/fork_schedule":                  `{"data":[{"previous_version":"0x01","current_version":"0x90000076","epoch":"353024"}]}`,
			"/eth/v1/beacon/headers/finalized":              `{"data":{"root":"` + root + `","header":{"message":{"slot":"11857024"}}}}`,
			"/eth/v1/beacon/light_client/bootstrap/" + root: `{"version":"gloas","data":{"header":{"execution_block_hash":"0xcc"}}}`,
		}[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	b, err := NewBeacon(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c, err := b.FinalizedCheckpoint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.Slot != 11857024 || c.BlockRoot != root {
		t.Fatalf("checkpoint %d %s", c.Slot, c.BlockRoot)
	}
	msg, err := c.InstantiateMsg("fetch1owner")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"bootstrap":{"header":{"execution_block_hash":"cc"}},"fork_schedule":[{"epoch":"353024","version":"90000076"}],` +
		`"genesis_time":"1655733600","genesis_validators_root":"d8ea","owner":"fetch1owner","trusted_block_root":"` + root[2:] + `"}`
	if string(msg) != want {
		t.Fatalf("got  %s\nwant %s", msg, want)
	}
}
