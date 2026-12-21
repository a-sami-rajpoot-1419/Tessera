// Spike S2: verify a Neutron abci_query proof for a raw wasm storage key with
// the official cosmos/ics23 library, against the app hash committed in the
// next block header. Usage: ics23check <rpc-url> <abci_query response JSON>
package main

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"

	ics23 "github.com/cosmos/ics23/go"
)

type queryResp struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Height   string `json:"height"`
	ProofOps struct {
		Ops []struct {
			Type string `json:"type"`
			Key  string `json:"key"`
			Data string `json:"data"`
		} `json:"ops"`
	} `json:"proofOps"`
}

func main() {
	if err := run(os.Args[1], os.Args[2]); err != nil {
		slog.Error("ics23check failed", "err", err)
		os.Exit(1)
	}
}

func run(rpc, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read proof: %w", err)
	}
	var q queryResp
	if err := json.Unmarshal(raw, &q); err != nil {
		return fmt.Errorf("decode proof: %w", err)
	}
	key, _ := base64.StdEncoding.DecodeString(q.Key)
	value, _ := base64.StdEncoding.DecodeString(q.Value)
	h, err := strconv.ParseInt(q.Height, 10, 64)
	if err != nil {
		return fmt.Errorf("height: %w", err)
	}
	appHash, err := appHashAt(rpc, h+1)
	if err != nil {
		return err
	}
	if len(q.ProofOps.Ops) != 2 {
		return fmt.Errorf("want 2 proof ops, got %d", len(q.ProofOps.Ops))
	}

	var iavlProof, storeProof ics23.CommitmentProof
	if err := decodeOp(q.ProofOps.Ops[0].Data, &iavlProof); err != nil {
		return err
	}
	if err := decodeOp(q.ProofOps.Ops[1].Data, &storeProof); err != nil {
		return err
	}
	storeKey, _ := base64.StdEncoding.DecodeString(q.ProofOps.Ops[1].Key)

	// Step 1: the IAVL proof yields the wasm store root.
	storeRoot, err := iavlProof.Calculate()
	if err != nil {
		return fmt.Errorf("calculate iavl root: %w", err)
	}
	if !ics23.VerifyMembership(ics23.IavlSpec, storeRoot, &iavlProof, key, value) {
		return fmt.Errorf("iavl membership failed")
	}
	// Step 2: the multistore simple-merkle proof binds store root to the app hash.
	if !ics23.VerifyMembership(ics23.TendermintSpec, appHash, &storeProof, storeKey, storeRoot) {
		return fmt.Errorf("multistore membership failed")
	}

	ex := iavlProof.GetExist()
	fmt.Printf("query height %d, app hash taken from header %d: %X\n", h, h+1, appHash)
	fmt.Printf("store %q root %X\n", storeKey, storeRoot)
	fmt.Printf("key %X value %X\n", key, value)
	fmt.Printf("iavl leaf op: hash=%v prehash_key=%v prehash_value=%v length=%v prefix=%X\n",
		ex.Leaf.Hash, ex.Leaf.PrehashKey, ex.Leaf.PrehashValue, ex.Leaf.Length, ex.Leaf.Prefix)
	fmt.Printf("iavl path length %d; multistore path length %d\n", len(ex.Path), len(storeProof.GetExist().Path))
	fmt.Println("VERIFIED: iavl (IavlSpec) and multistore (TendermintSpec) membership against the header app hash")

	// Negative controls: a flipped value and a wrong key must both fail.
	bad := append([]byte{}, value...)
	bad[0] ^= 1
	if ics23.VerifyMembership(ics23.IavlSpec, storeRoot, &iavlProof, key, bad) {
		return fmt.Errorf("negative control: tampered value verified")
	}
	badKey := append([]byte{}, key...)
	badKey[len(badKey)-1] ^= 1
	if ics23.VerifyMembership(ics23.IavlSpec, storeRoot, &iavlProof, badKey, value) {
		return fmt.Errorf("negative control: tampered key verified")
	}
	fmt.Println("negative controls rejected: tampered value, tampered key")
	return nil
}

func decodeOp(b64 string, out *ics23.CommitmentProof) error {
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return fmt.Errorf("proof op base64: %w", err)
	}
	if err := out.Unmarshal(b); err != nil {
		return fmt.Errorf("proof op protobuf: %w", err)
	}
	return nil
}

func appHashAt(rpc string, height int64) ([]byte, error) {
	resp, err := http.Get(fmt.Sprintf("%s/header?height=%d", rpc, height))
	if err != nil {
		return nil, fmt.Errorf("fetch header: %w", err)
	}
	defer resp.Body.Close()
	var r struct {
		Result struct {
			Header struct {
				AppHash string `json:"app_hash"`
			} `json:"header"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("decode header: %w", err)
	}
	return hex.DecodeString(r.Result.Header.AppHash)
}
