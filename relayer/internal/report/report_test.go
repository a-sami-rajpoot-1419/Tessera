package report

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"
	"github.com/stretchr/testify/require"
)

// test-vectors/relayer-report.json is checked here and by the website's verifier, so the
// two hash the same struct. Regenerate with UPDATE_VECTORS=1 only on a deliberate change.
const vectorPath = "../../../test-vectors/relayer-report.json"

type vector struct {
	Comment    string         `json:"comment"`
	PrivateKey string         `json:"private_key"`
	Domain     map[string]any `json:"domain"`
	Report     Report         `json:"report"`
	Digest     string         `json:"digest"`
	Signer     string         `json:"signer"`
	Signature  string         `json:"signature"`
}

const testKey = "0x1111111111111111111111111111111111111111111111111111111111111111"

func TestSignatureMatchesTheSharedVector(t *testing.T) {
	d := Domain{ChainID: 11155111, BondManager: common.HexToAddress("0x00000000000000000000000000000000000000b0")}
	r := Report{Operator: "operator-a", Roles: []string{"indexer", "watcher"}, Version: "v0.2.0",
		NeutronAddress: "neutron1qypqxpq9qcrsszg2pvxq6rs0zqg3yyc5ma9uum", SepoliaBlock: 12382741,
		NeutronHeight: 20692, IssuedAt: 1766361600}
	key, err := crypto.HexToECDSA(strings.TrimPrefix(testKey, "0x"))
	require.NoError(t, err)
	sig, err := Sign(key, d, r)
	require.NoError(t, err)
	digest, _, err := apitypes.TypedDataAndHash(TypedData(d, r))
	require.NoError(t, err)

	// The signature recovers to the key's address.
	rec := append([]byte(nil), sig...)
	rec[64] -= 27
	pub, err := crypto.SigToPub(digest, rec)
	require.NoError(t, err)
	require.Equal(t, crypto.PubkeyToAddress(key.PublicKey), crypto.PubkeyToAddress(*pub))

	got := vector{
		Comment:    "EIP-712 RelayerReport; relayer/internal/report and frontend/lib/server/report.ts must agree. Test key only.",
		PrivateKey: testKey,
		Domain: map[string]any{"name": DomainName, "version": DomainVersion, "chainId": d.ChainID,
			"verifyingContract": d.BondManager.Hex()},
		Report: r, Digest: hexutil.Encode(digest), Signer: crypto.PubkeyToAddress(key.PublicKey).Hex(),
		Signature: hexutil.Encode(sig),
	}
	if os.Getenv("UPDATE_VECTORS") == "1" {
		raw, err := json.MarshalIndent(got, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(vectorPath, append(raw, '\n'), 0o644))
	}
	raw, err := os.ReadFile(vectorPath)
	require.NoError(t, err)
	var want vector
	require.NoError(t, json.Unmarshal(raw, &want))
	require.Equal(t, want.Digest, got.Digest)
	require.Equal(t, want.Signature, got.Signature)
	require.Equal(t, want.Signer, got.Signer)
}

func TestSendPostsASignedEnvelopeAndSurfacesRefusals(t *testing.T) {
	var got Envelope
	status := http.StatusAccepted
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, Path, r.URL.Path)
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		w.WriteHeader(status)
		if status != http.StatusAccepted {
			_, _ = w.Write([]byte(`{"error":{"code":"NOT_BONDED","message":"no bond","retryable":false}}`))
		}
	}))
	defer srv.Close()

	d := Domain{ChainID: 31337, BondManager: common.HexToAddress("0x00000000000000000000000000000000000000b0")}
	s, err := NewSender(srv.URL+"/", "devnet", testKey, d)
	require.NoError(t, err)
	now := time.Unix(1766361600, 0)
	require.NoError(t, s.Send(context.Background(), Report{Operator: "operator-a", Roles: []string{"watcher"}, Version: "v0.2.0"}, now))
	require.Equal(t, "devnet", got.Network)
	require.Equal(t, uint64(now.Unix()), got.Report.IssuedAt)
	require.Equal(t, s.Address().Hex(), got.Signer)

	sig, err := hexutil.Decode(got.Signature)
	require.NoError(t, err)
	want, err := Sign(s.key, d, got.Report)
	require.NoError(t, err)
	require.Equal(t, want, sig, "the posted signature covers the posted report")

	status = http.StatusForbidden
	err = s.Send(context.Background(), Report{Operator: "operator-a", Roles: []string{"watcher"}, Version: "v0.2.0"}, now)
	var re *Error
	require.ErrorAs(t, err, &re)
	require.Equal(t, "NOT_BONDED", re.Code)
	require.Equal(t, http.StatusForbidden, re.Status)
	require.NotContains(t, err.Error(), strings.TrimPrefix(testKey, "0x"))
}

func TestNewSenderRefusesABadKeyWithoutEchoingIt(t *testing.T) {
	_, err := NewSender("https://x.example", "testnet", "0xnotakey", Domain{})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "notakey")
}
