package main

import (
	cmtcrypto "github.com/cometbft/cometbft/proto/tendermint/crypto"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/tendermint"
)

// flatExistence is an ICS23 existence proof in the shape TesseraInbox takes
// (Ics23.ExistenceProof): only the parts the spec leaves variable. Path
// prefixes and suffixes are parallel arrays so Foundry can parse them.
type flatExistence struct {
	Key          string   `json:"key"`
	Value        string   `json:"value"`
	LeafPrefix   string   `json:"leaf_prefix"`
	PathPrefixes []string `json:"path_prefixes"`
	PathSuffixes []string `json:"path_suffixes"`
}

type flatWasmProof struct {
	IAVL       flatExistence `json:"iavl"`
	Multistore flatExistence `json:"multistore"`
}

// flattenWasmProof verifies the two proof ops with the reference ics23 implementation
// (tendermint.FlattenWasmProof) and returns them in the fixture's JSON shape.
func flattenWasmProof(ops []cmtcrypto.ProofOp, key, value, appHash []byte) (*flatWasmProof, error) {
	p, err := tendermint.FlattenWasmProof(ops, key, value, appHash)
	if err != nil {
		return nil, err
	}
	return &flatWasmProof{IAVL: flatOf(p.Iavl), Multistore: flatOf(p.Multistore)}, nil
}

func flatOf(ep contracts.ExistenceProof) flatExistence {
	f := flatExistence{
		Key: hx(ep.Key), Value: hx(ep.Value), LeafPrefix: hx(ep.LeafPrefix),
		PathPrefixes: []string{}, PathSuffixes: []string{},
	}
	for _, in := range ep.Path {
		f.PathPrefixes = append(f.PathPrefixes, hx(in.Prefix))
		f.PathSuffixes = append(f.PathSuffixes, hx(in.Suffix))
	}
	return f
}
