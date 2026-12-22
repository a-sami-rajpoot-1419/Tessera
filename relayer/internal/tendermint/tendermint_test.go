package tendermint

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tessera-bridge/tessera/internal/contracts"
)

// The contract tests run on these fixtures, so agreeing with them means agreeing with
// TendermintLightClient: the votes' sign-bytes and validity come from CometBFT's own code.
const fixtureDir = "../../../contracts-evm/test/fixtures/comet"

type fixture struct {
	Scenario      string `json:"scenario"`
	TrustedHeight uint64 `json:"trusted_height"`
	Submission    string `json:"submission"`
	Votes         []struct {
		Index     int    `json:"index"`
		Flag      int    `json:"flag"`
		Valid     bool   `json:"valid"`
		SignBytes string `json:"sign_bytes"`
	} `json:"votes"`
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.TrimPrefix(s, "0x"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func loadFixtures(t *testing.T) map[string]fixture {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(fixtureDir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures in %s: %v", fixtureDir, err)
	}
	out := map[string]fixture{}
	for _, p := range paths {
		raw, err := os.ReadFile(p) // #nosec G304 -- test fixtures
		if err != nil {
			t.Fatal(err)
		}
		var f fixture
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		out[filepath.Base(p)] = f
	}
	return out
}

// decodeFixture decodes a fixture's submission (the bare HeaderSubmission tuple) by
// prefixing the trusted height, so it goes through DecodeSubmission like a log payload.
func decodeFixture(t *testing.T, f fixture) contracts.HeaderSubmission {
	t.Helper()
	args := contracts.MustABI(contracts.TendermintLightClient).Methods["submitHeader"].Inputs
	vals, err := args[1:].Unpack(unhex(t, f.Submission))
	if err != nil {
		t.Fatal(err)
	}
	sub, err := contracts.Convert[contracts.HeaderSubmission](vals[0])
	if err != nil {
		t.Fatal(err)
	}
	enc, err := contracts.EncodeSubmission(f.TrustedHeight, sub)
	if err != nil {
		t.Fatal(err)
	}
	trusted, got, err := contracts.DecodeSubmission(enc)
	if err != nil {
		t.Fatal(err)
	}
	if trusted != f.TrustedHeight {
		t.Fatalf("trusted height %d, want %d", trusted, f.TrustedHeight)
	}
	return got
}

func TestSignBytesAndValidityMatchCometBFT(t *testing.T) {
	for name, f := range loadFixtures(t) {
		sub := decodeFixture(t, f)
		var wantBad []int
		for _, v := range f.Votes {
			if v.Flag != 2 {
				continue
			}
			got, err := SignBytes(sub, v.Index)
			if err != nil {
				t.Fatalf("%s vote %d: %v", name, v.Index, err)
			}
			if hex.EncodeToString(got) != strings.TrimPrefix(v.SignBytes, "0x") {
				t.Fatalf("%s vote %d: sign-bytes differ from CometBFT", name, v.Index)
			}
			if !v.Valid {
				wantBad = append(wantBad, v.Index)
			}
		}
		bad, err := InvalidSignatures(sub)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(bad, wantBad) {
			t.Fatalf("%s: invalid signatures %v, want %v", name, bad, wantBad)
		}
	}
}

func TestForgedSignatureIsFound(t *testing.T) {
	f := loadFixtures(t)["synthetic-forged-signature.json"]
	bad, err := InvalidSignatures(decodeFixture(t, f))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(bad, []int{2}) {
		t.Fatalf("got %v, want [2]", bad)
	}
}

func TestSignBytesRejectsNonCommitVotesAndBadIndexes(t *testing.T) {
	f := loadFixtures(t)["synthetic-absent-nil-round1.json"]
	sub := decodeFixture(t, f)
	for _, v := range f.Votes {
		if v.Flag == 2 {
			continue
		}
		if _, err := SignBytes(sub, v.Index); err == nil {
			t.Fatalf("vote %d with flag %d accepted", v.Index, v.Flag)
		}
	}
	for _, i := range []int{-1, len(sub.Commit.Signatures)} {
		if _, err := SignBytes(sub, i); err == nil {
			t.Fatalf("index %d accepted", i)
		}
	}
}

func TestInvalidSignaturesRejectsMismatchedLengths(t *testing.T) {
	sub := decodeFixture(t, loadFixtures(t)["synthetic-adjacent-4.json"])
	sub.Validators = sub.Validators[:3]
	if _, err := InvalidSignatures(sub); err == nil {
		t.Fatal("mismatched validators accepted")
	}
}

func TestCommitmentKey(t *testing.T) {
	var id [32]byte
	id[0], id[31] = 0xaa, 0xbb
	outbox := make([]byte, 32)
	outbox[0] = 0x11
	k := CommitmentKey(outbox, id)
	if len(k) != 66 || k[0] != 0x03 || k[1] != 0x11 || k[33] != 0x01 || k[34] != 0xaa || k[65] != 0xbb {
		t.Fatalf("key %x", k)
	}
}
