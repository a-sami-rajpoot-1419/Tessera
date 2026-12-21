package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"

	cmtcrypto "github.com/cometbft/cometbft/proto/tendermint/crypto"
	ics23 "github.com/cosmos/ics23/go"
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

func sameLeafSpec(op *ics23.LeafOp, spec *ics23.ProofSpec) bool {
	l := spec.LeafSpec
	return op.Hash == l.Hash && op.PrehashKey == l.PrehashKey && op.PrehashValue == l.PrehashValue &&
		op.Length == l.Length && bytes.HasPrefix(op.Prefix, l.Prefix)
}

func flatten(ep *ics23.ExistenceProof, spec *ics23.ProofSpec) (flatExistence, error) {
	if !sameLeafSpec(ep.Leaf, spec) {
		return flatExistence{}, errors.New("leaf op does not match the spec")
	}
	f := flatExistence{
		Key: hx(ep.Key), Value: hx(ep.Value), LeafPrefix: hx(ep.Leaf.Prefix),
		PathPrefixes: []string{}, PathSuffixes: []string{},
	}
	for _, in := range ep.Path {
		if in.Hash != spec.InnerSpec.Hash {
			return flatExistence{}, errors.New("inner hash op does not match the spec")
		}
		f.PathPrefixes = append(f.PathPrefixes, hx(in.Prefix))
		f.PathSuffixes = append(f.PathSuffixes, hx(in.Suffix))
	}
	return f, nil
}

// flattenWasmProof verifies the two proof ops with the reference ics23
// implementation (IavlSpec, then TendermintSpec against appHash) and returns
// them flattened. A proof that fails the reference check is never written.
func flattenWasmProof(ops []cmtcrypto.ProofOp, key, value, appHash []byte) (*flatWasmProof, error) {
	if len(ops) != 2 || ops[0].Type != "ics23:iavl" || ops[1].Type != "ics23:simple" {
		return nil, errors.New("expected proof ops ics23:iavl, ics23:simple")
	}
	var iavlCP, msCP ics23.CommitmentProof
	if err := iavlCP.Unmarshal(ops[0].Data); err != nil {
		return nil, fmt.Errorf("iavl proof: %w", err)
	}
	if err := msCP.Unmarshal(ops[1].Data); err != nil {
		return nil, fmt.Errorf("multistore proof: %w", err)
	}
	iavl, ms := iavlCP.GetExist(), msCP.GetExist()
	if iavl == nil || ms == nil {
		return nil, errors.New("not existence proofs")
	}
	storeRoot, err := iavl.Calculate()
	if err != nil {
		return nil, fmt.Errorf("iavl calculate: %w", err)
	}
	if !ics23.VerifyMembership(ics23.IavlSpec, storeRoot, &iavlCP, key, value) {
		return nil, errors.New("reference ics23 rejects the iavl proof")
	}
	if !ics23.VerifyMembership(ics23.TendermintSpec, appHash, &msCP, []byte("wasm"), storeRoot) {
		return nil, fmt.Errorf("reference ics23 rejects the multistore proof against app hash %s", hex.EncodeToString(appHash))
	}
	fi, err := flatten(iavl, ics23.IavlSpec)
	if err != nil {
		return nil, fmt.Errorf("iavl: %w", err)
	}
	fm, err := flatten(ms, ics23.TendermintSpec)
	if err != nil {
		return nil, fmt.Errorf("multistore: %w", err)
	}
	return &flatWasmProof{IAVL: fi, Multistore: fm}, nil
}
