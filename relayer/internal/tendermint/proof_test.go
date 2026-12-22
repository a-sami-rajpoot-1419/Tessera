package tendermint

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"strconv"
	"testing"

	cmtcrypto "github.com/cometbft/cometbft/proto/tendermint/crypto"
	"github.com/ethereum/go-ethereum/common"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// A real burn on the devnet: its abci_query proof ops and the app hash of the header after.
const burnFixture = "../../../contracts-evm/test/fixtures/e2e/neutron-burn.json"

// The website builds the same execute call in TypeScript for a visitor to sign
// (frontend/lib/server/deliver.ts); its test compares against this file byte for byte.
const executeGolden = "testdata/neutron-burn-execute.golden.json"

type burnFile struct {
	AppHash       string `json:"app_hash"`
	AppHashHeight uint64 `json:"app_hash_height"`
	IavlKey       string `json:"iavl_key"`
	Value         string `json:"value"`
	ProofOps      []struct {
		Type string `json:"type"`
		Key  string `json:"key"`
		Data string `json:"data"`
	} `json:"proof_ops"`
	Extra struct {
		ID      string `json:"id"`
		Message struct {
			Version   uint8  `json:"version"`
			SrcDomain string `json:"src_domain"`
			SrcApp    string `json:"src_app"`
			Nonce     string `json:"nonce"`
			DstDomain string `json:"dst_domain"`
			DstApp    string `json:"dst_app"`
			Payload   string `json:"payload"`
		} `json:"message"`
	} `json:"extra"`
}

type golden struct {
	Height   uint64 `json:"height"`
	Calldata string `json:"calldata"`
}

func TestExecuteCalldataGolden(t *testing.T) {
	raw, err := os.ReadFile(burnFixture)
	if err != nil {
		t.Fatal(err)
	}
	var f burnFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	ops := make([]cmtcrypto.ProofOp, len(f.ProofOps))
	for i, op := range f.ProofOps {
		ops[i] = cmtcrypto.ProofOp{Type: op.Type, Key: unhex(t, op.Key), Data: unhex(t, op.Data)}
	}
	proof, err := FlattenWasmProof(ops, unhex(t, f.IavlKey), unhex(t, f.Value), unhex(t, f.AppHash))
	if err != nil {
		t.Fatal(err)
	}
	m := f.Extra.Message
	nonce, err := strconv.ParseUint(m.Nonce, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	msg := contracts.Message{
		Version: m.Version, SrcDomain: common.HexToHash(m.SrcDomain), SrcApp: common.HexToHash(m.SrcApp), Nonce: nonce,
		DstDomain: common.HexToHash(m.DstDomain), DstApp: common.HexToHash(m.DstApp), Payload: unhex(t, m.Payload),
	}
	data, err := contracts.MustABI(contracts.Inbox).Pack("execute", msg, f.AppHashHeight, proof)
	if err != nil {
		t.Fatal(err)
	}
	got := golden{Height: f.AppHashHeight, Calldata: "0x" + hex.EncodeToString(data)}

	if *update {
		out, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(executeGolden, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rawGolden, err := os.ReadFile(executeGolden)
	if err != nil {
		t.Fatalf("%v (run go test -run TestExecuteCalldataGolden -update)", err)
	}
	var want golden
	if err := json.Unmarshal(rawGolden, &want); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("execute calldata differs from %s", executeGolden)
	}
}
