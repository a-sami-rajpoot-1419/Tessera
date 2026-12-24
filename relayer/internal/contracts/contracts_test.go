package contracts

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

// test-vectors/messages.json pins the outbox's ERC-7201 storage layout; the Solidity
// storage-layout test and the Neutron inbox read the same file.
func TestCommitmentSlotMatchesTheVectors(t *testing.T) {
	raw, err := os.ReadFile("../../../test-vectors/messages.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Messages []struct {
			ID          string `json:"id"`
			SepoliaSlot string `json:"sepolia_slot"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Messages) == 0 {
		t.Fatal("no vectors")
	}
	for _, m := range v.Messages {
		if got := CommitmentSlot(common.HexToHash(m.ID)); got != common.HexToHash(m.SepoliaSlot) {
			t.Fatalf("message %s: slot %s, want %s", m.ID, got, m.SepoliaSlot)
		}
	}
}

func TestDecodeRevert(t *testing.T) {
	a := MustABI(Inbox)
	id := [32]byte{7}
	data, err := a.Errors["AlreadyExecuted"].Inputs.Pack(id)
	if err != nil {
		t.Fatal(err)
	}
	sel := a.Errors["AlreadyExecuted"].ID
	r := DecodeRevert(a, append(sel[:4:4], data...))
	if r == nil || r.Name != "AlreadyExecuted" || r.Args[0].([32]byte) != id {
		t.Fatalf("decoded %+v", r)
	}
	if !IsRevert(r, "AlreadyExecuted") || IsRevert(r, "WrongSource") {
		t.Fatal("IsRevert")
	}
	if DecodeRevert(a, []byte{1, 2, 3, 4, 5}) != nil || DecodeRevert(a, []byte{1}) != nil {
		t.Fatal("unknown selector decoded")
	}
}

func TestDecodeRevertNamesTheErrorsOfContractsCalledOnTheWay(t *testing.T) {
	// submitHeader reverts with BondManager's error when the bond is too small.
	bonds := MustABI(BondManager)
	var name string
	for n := range bonds.Errors {
		if _, own := MustABI(TendermintLightClient).Errors[n]; !own && len(bonds.Errors[n].Inputs) == 0 {
			name = n
		}
	}
	if name == "" {
		t.Fatal("BondManager has no error of its own")
	}
	id := bonds.Errors[name].ID
	if r := DecodeRevert(MustABI(TendermintLightClient), id[:4]); r == nil || r.Name != name {
		t.Fatalf("decoded %v, want %s", r, name)
	}
}

func TestConvertReportsAMismatchInsteadOfPanicking(t *testing.T) {
	if _, err := Convert[PendingHeader](uint64(1)); err == nil {
		t.Fatal("mismatch accepted")
	}
	if v, err := Convert[uint64](uint64(9)); err != nil || v != 9 {
		t.Fatalf("%v %v", v, err)
	}
}
