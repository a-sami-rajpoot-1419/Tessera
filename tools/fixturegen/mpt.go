package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient/gethclient"
	"github.com/ethereum/go-ethereum/rlp"
	gethrpc "github.com/ethereum/go-ethereum/rpc"
	"github.com/ethereum/go-ethereum/trie"
	"github.com/ethereum/go-ethereum/triedb"
)

// orderedProof records proof nodes in the order trie.Prove writes them
// (root first), which is the order the verifier consumes them.
type orderedProof struct{ nodes []string }

func (o *orderedProof) Put(_ []byte, value []byte) error {
	o.nodes = append(o.nodes, hx(value))
	return nil
}
func (o *orderedProof) Delete([]byte) error { return errors.New("unsupported") }

type mptCase struct {
	Name  string   `json:"name"`
	Key   string   `json:"key"`
	Value string   `json:"value"`
	Proof []string `json:"proof"`
}

type mptSynthetic struct {
	Provenance vectorProvenance `json:"provenance"`
	Root       string           `json:"root"`
	Cases      []mptCase        `json:"cases"`
	Absent     mptCase          `json:"absent"`
}

// cmdMptSynthetic builds a trie with go-ethereum's own trie implementation.
// Keys share long prefixes so that short leaves are embedded in their parent
// (nodes under 32 bytes), a case large real tries contain but small ones may not.
func cmdMptSynthetic(argv []string) error {
	fs := flag.NewFlagSet("mpt-synthetic", flag.ContinueOnError)
	out := fs.String("out", "", "output file")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("-out is required")
	}
	tr := trie.NewEmpty(triedb.NewDatabase(rawdb.NewMemoryDatabase(), nil))
	type kv struct{ name, k, v []byte }
	var entries []kv
	add := func(name string, k, v []byte) {
		entries = append(entries, kv{[]byte(name), k, v})
	}
	prefix := deterministicBytes("shared-prefix", 30)
	// Two keys differing only in the last byte: their leaves are tiny and embedded.
	add("embedded_leaf_a", append(append([]byte{}, prefix...), 0x00, 0x01), []byte{0x01})
	add("embedded_leaf_b", append(append([]byte{}, prefix...), 0x00, 0x02), []byte{0x02})
	// A sibling sharing the first 30 bytes, forcing an extension node.
	add("extension_sibling", append(append([]byte{}, prefix...), 0x10, 0x00), []byte{0x03})
	for i := 0; i < 40; i++ {
		v, _ := rlp.EncodeToBytes(big.NewInt(int64(1000 + i)))
		add(fmt.Sprintf("random_%02d", i), deterministicBytes(fmt.Sprintf("k%d", i), 32), v)
	}
	long := deterministicBytes("long-value", 100)
	add("long_value", deterministicBytes("long-key", 32), long)
	for _, e := range entries {
		if err := tr.Update(e.k, e.v); err != nil {
			return fmt.Errorf("trie update: %w", err)
		}
	}
	res := mptSynthetic{
		Provenance: vectorProvenance{Tool: Version, Spec: "SPEC.md §7.2",
			Description: "go-ethereum trie.Prove over a deterministic trie. Regenerate: go run ./fixturegen mpt-synthetic -out FILE"},
		Root: hx(tr.Hash().Bytes()),
	}
	for _, e := range entries {
		var p orderedProof
		if err := tr.Prove(e.k, &p); err != nil {
			return fmt.Errorf("prove %s: %w", e.name, err)
		}
		res.Cases = append(res.Cases, mptCase{Name: string(e.name), Key: hx(e.k), Value: hx(e.v), Proof: p.nodes})
	}
	absentKey := append(append([]byte{}, prefix...), 0x00, 0x03)
	var p orderedProof
	if err := tr.Prove(absentKey, &p); err != nil {
		return fmt.Errorf("prove absent: %w", err)
	}
	res.Absent = mptCase{Name: "absent", Key: hx(absentKey), Proof: p.nodes}
	return writeJSON(*out, res)
}

// cmdEthProof records eth_getProof for one storage slot together with the
// block's state root, from any Ethereum JSON-RPC endpoint (Sepolia, anvil).
func cmdEthProof(ctx context.Context, argv []string) error {
	fs := flag.NewFlagSet("ethproof", flag.ContinueOnError)
	rpcURL := fs.String("rpc", "", "Ethereum JSON-RPC URL")
	address := fs.String("address", "", "contract address")
	slot := fs.String("slot", "", "storage slot (32-byte hex)")
	block := fs.Int64("block", -1, "block number (default: latest)")
	extra := fs.String("extra", "", "optional JSON object merged into the fixture as \"extra\"")
	out := fs.String("out", "", "output file")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *rpcURL == "" || *address == "" || *slot == "" || *out == "" {
		return errors.New("-rpc, -address, -slot and -out are required")
	}
	rc, err := gethrpc.DialContext(ctx, *rpcURL)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer rc.Close()
	var hdr struct {
		Number    string      `json:"number"`
		Hash      common.Hash `json:"hash"`
		StateRoot common.Hash `json:"stateRoot"`
	}
	tag := "latest"
	if *block >= 0 {
		tag = fmt.Sprintf("0x%x", *block)
	}
	if err := rc.CallContext(ctx, &hdr, "eth_getBlockByNumber", tag, false); err != nil {
		return fmt.Errorf("block: %w", err)
	}
	num, ok := new(big.Int).SetString(hdr.Number, 0)
	if !ok {
		return fmt.Errorf("bad block number %q", hdr.Number)
	}
	gc := gethclient.New(rc)
	res, err := gc.GetProof(ctx, common.HexToAddress(*address), []string{*slot}, num)
	if err != nil {
		return fmt.Errorf("eth_getProof: %w", err)
	}
	if len(res.StorageProof) != 1 {
		return errors.New("expected one storage proof")
	}
	sp := res.StorageProof[0]
	fixture := map[string]any{
		"provenance":    provenance{Tool: Version, Source: *rpcURL, Height: num.Int64(), Generated: now()},
		"block_number":  num.Uint64(),
		"block_hash":    hdr.Hash.Hex(),
		"state_root":    hdr.StateRoot.Hex(),
		"address":       res.Address.Hex(),
		"account_proof": res.AccountProof,
		"storage_hash":  res.StorageHash.Hex(),
		"slot":          *slot,
		"slot_trie_key": hx(crypto.Keccak256(common.HexToHash(*slot).Bytes())),
		"value":         hx(sp.Value.Bytes()),
		"storage_proof": sp.Proof,
	}
	if *extra != "" {
		var e any
		if err := json.Unmarshal([]byte(*extra), &e); err != nil {
			return fmt.Errorf("-extra: %w", err)
		}
		fixture["extra"] = e
	}
	return writeJSON(*out, fixture)
}
