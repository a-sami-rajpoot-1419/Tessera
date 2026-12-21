package main

import (
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestSyntheticCommitVerifiesAndIsDeterministic(t *testing.T) {
	for _, n := range []int{1, 4, 25, 150} {
		sh1, vs1, err := syntheticCommit("tessera-test-1", 100, n)
		if err != nil {
			t.Fatalf("n=%d: %v", n, err)
		}
		f, err := buildCometFixture(provenance{Synthetic: true}, sh1, vs1)
		if err != nil {
			t.Fatalf("n=%d: fixture: %v", n, err)
		}
		for _, v := range f.Votes {
			if v.SignatureOK == nil || !*v.SignatureOK {
				t.Fatalf("n=%d: vote %d not valid", n, v.Index)
			}
		}
		sh2, _, err := syntheticCommit("tessera-test-1", 100, n)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(sh1)
		b, _ := json.Marshal(sh2)
		if string(a) != string(b) {
			t.Fatalf("n=%d: synthetic commit not deterministic", n)
		}
	}
}

func TestTamperedSignatureIsReportedInvalid(t *testing.T) {
	sh, vs, err := syntheticCommit("tessera-test-1", 100, 10)
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt the last signature: the commit still has > 2/3 power from the
	// others, so the per-vote check is what must catch it.
	last := len(sh.Commit.Signatures) - 1
	sh.Commit.Signatures[last].Signature[0] ^= 1
	f, err := buildCometFixture(provenance{Synthetic: true}, sh, vs)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if ok := f.Votes[last].SignatureOK; ok == nil || *ok {
		t.Fatalf("tampered vote reported valid")
	}
}

func TestDecodeBech32(t *testing.T) {
	// Vector from the relayer address test: HASH160 of the secp256k1 generator.
	got, err := decodeBech32("neutron1w508d6qejxtdg4y5r3zarvary0c5xw7k7z7c4l")
	if err != nil {
		t.Fatal(err)
	}
	if want := "751e76e8199196d454941c45d1b3a323f1433bd6"; hex.EncodeToString(got) != want {
		t.Fatalf("got %x want %s", got, want)
	}
	if _, err := decodeBech32("neutron1w508d6qejxtdg4y5r3zarvary0c5xw7k7z7c4x"); err == nil {
		t.Fatal("bad checksum accepted")
	}
}

func TestBeaconHeaderRoot(t *testing.T) {
	// All-zero header: hash_tree_root is the root of eight zero leaves (zero_hashes[3]).
	h := beaconHeader{Slot: "0", ProposerIndex: "0",
		ParentRoot: "0x" + zeros(64), StateRoot: "0x" + zeros(64), BodyRoot: "0x" + zeros(64)}
	got, err := h.hashTreeRoot()
	if err != nil {
		t.Fatal(err)
	}
	const want = "c78009fdf07fc56a11f122370658a353aaa542ed63e44c4bc15ff4cd105ab33c"
	if hex.EncodeToString(got) != want {
		t.Fatalf("got %x want %s", got, want)
	}
	if _, err := (beaconHeader{Slot: "x"}).hashTreeRoot(); err == nil {
		t.Fatal("bad slot accepted")
	}
}

func zeros(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '0'
	}
	return string(b)
}
