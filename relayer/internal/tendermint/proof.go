package tendermint

import (
	"bytes"
	"errors"
	"fmt"

	cmtcrypto "github.com/cometbft/cometbft/proto/tendermint/crypto"
	ics23 "github.com/cosmos/ics23/go"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

// CommitmentKey is the IAVL key of an outbox commitment in the wasm store:
// 0x03 ‖ contract address (32 bytes) ‖ 0x01 ‖ id (SPEC §5.2, spike S1).
func CommitmentKey(outbox []byte, id [32]byte) []byte {
	k := make([]byte, 0, 1+len(outbox)+1+32)
	k = append(k, 0x03)
	k = append(k, outbox...)
	k = append(k, 0x01)
	return append(k, id[:]...)
}

// CommitmentValue is what the outbox stores for a sent message.
var CommitmentValue = []byte{0x01}

// FlattenWasmProof checks the two proof ops of an abci_query on /store/wasm/key with the
// reference ics23 implementation (IavlSpec, then TendermintSpec against appHash) and
// returns them in the contract's form. A proof the reference rejects is never returned.
func FlattenWasmProof(ops []cmtcrypto.ProofOp, key, value, appHash []byte) (contracts.WasmProof, error) {
	if len(ops) != 2 || ops[0].Type != "ics23:iavl" || ops[1].Type != "ics23:simple" {
		return contracts.WasmProof{}, errors.New("expected proof ops ics23:iavl, ics23:simple")
	}
	var iavlCP, msCP ics23.CommitmentProof
	if err := iavlCP.Unmarshal(ops[0].Data); err != nil {
		return contracts.WasmProof{}, fmt.Errorf("iavl proof: %w", err)
	}
	if err := msCP.Unmarshal(ops[1].Data); err != nil {
		return contracts.WasmProof{}, fmt.Errorf("multistore proof: %w", err)
	}
	iavl, ms := iavlCP.GetExist(), msCP.GetExist()
	if iavl == nil || ms == nil {
		return contracts.WasmProof{}, errors.New("not existence proofs")
	}
	storeRoot, err := iavl.Calculate()
	if err != nil {
		return contracts.WasmProof{}, fmt.Errorf("iavl calculate: %w", err)
	}
	if !ics23.VerifyMembership(ics23.IavlSpec, storeRoot, &iavlCP, key, value) {
		return contracts.WasmProof{}, errors.New("reference ics23 rejects the iavl proof")
	}
	if !ics23.VerifyMembership(ics23.TendermintSpec, appHash, &msCP, []byte("wasm"), storeRoot) {
		return contracts.WasmProof{}, fmt.Errorf("reference ics23 rejects the multistore proof against app hash %X", appHash)
	}
	fi, err := flatten(iavl, ics23.IavlSpec)
	if err != nil {
		return contracts.WasmProof{}, fmt.Errorf("iavl: %w", err)
	}
	fm, err := flatten(ms, ics23.TendermintSpec)
	if err != nil {
		return contracts.WasmProof{}, fmt.Errorf("multistore: %w", err)
	}
	return contracts.WasmProof{Iavl: fi, Multistore: fm}, nil
}

func flatten(ep *ics23.ExistenceProof, spec *ics23.ProofSpec) (contracts.ExistenceProof, error) {
	l := spec.LeafSpec
	if ep.Leaf.Hash != l.Hash || ep.Leaf.PrehashKey != l.PrehashKey || ep.Leaf.PrehashValue != l.PrehashValue ||
		ep.Leaf.Length != l.Length || !bytes.HasPrefix(ep.Leaf.Prefix, l.Prefix) {
		return contracts.ExistenceProof{}, errors.New("leaf op does not match the spec")
	}
	f := contracts.ExistenceProof{Key: ep.Key, Value: ep.Value, LeafPrefix: ep.Leaf.Prefix, Path: []contracts.InnerOp{}}
	for _, in := range ep.Path {
		if in.Hash != spec.InnerSpec.Hash {
			return contracts.ExistenceProof{}, errors.New("inner hash op does not match the spec")
		}
		f.Path = append(f.Path, contracts.InnerOp{Prefix: in.Prefix, Suffix: in.Suffix})
	}
	return f, nil
}
