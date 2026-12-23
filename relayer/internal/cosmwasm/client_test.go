package cosmwasm

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/tessera-bridge/tessera/internal/deployments"
)

// The vector uses the secp256k1 generator point G as the public key. Its
// HASH160 (751e76e8199196d454941c45d1b3a323f1433bd6) is the standard BIP-173
// example value; the bech32 string was computed independently with the
// BIP-173 reference algorithm.
func TestCosmosAddress(t *testing.T) {
	pub, err := hex.DecodeString("0279be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798")
	if err != nil {
		t.Fatal(err)
	}
	got, err := cosmosAddress(pub, "neutron")
	if err != nil {
		t.Fatalf("cosmosAddress: %v", err)
	}
	const want = "neutron1w508d6qejxtdg4y5r3zarvary0c5xw7k7z7c4l"
	if got != want {
		t.Fatalf("cosmosAddress = %s, want %s", got, want)
	}
}

func TestCosmosAddressRejectsWrongLength(t *testing.T) {
	for _, n := range []int{0, 32, 65} {
		if _, err := cosmosAddress(make([]byte, n), "neutron"); err == nil {
			t.Fatalf("%d-byte key accepted", n)
		}
	}
}

// The BIP-39 test phrase "abandon … about" at m/44'/118'/0'/0/0 is the Cosmos ecosystem's
// standard vector (cosmos-sdk crypto/hd tests, Keplr): cosmos19rl4cm2hmr8afy4kldpxz3fka4jguq0auqdal4.
func TestKeyFromMnemonicMatchesTheCosmosVector(t *testing.T) {
	words := "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	keyHex, err := KeyFromMnemonic(words)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSigner(nil, deployments.CosmosChain{Bech32Prefix: "cosmos"}, keyHex)
	if err != nil {
		t.Fatal(err)
	}
	if addr := s.Address(); addr != "cosmos19rl4cm2hmr8afy4kldpxz3fka4jguq0auqdal4" {
		t.Fatalf("address %s", addr)
	}
	if _, err := KeyFromMnemonic("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon"); err == nil {
		t.Fatal("bad checksum accepted")
	}
}

// The fee is priced in the chain's own denom, so one relayer serves chains with 6 or 18 decimals.
func TestFeeUsesTheChainsDenomAndPrice(t *testing.T) {
	chain := deployments.CosmosChain{FeeDenom: "atestfet", GasPrice: deployments.GasPrice{Num: 1_000_000_000, Den: 1}}
	coin, err := field(encodeFee(chain, 2_500_000), 1)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	want = appendField(want, 1, []byte("atestfet"))
	want = appendField(want, 2, []byte("2500000000000000"))
	if !bytes.Equal(coin, want) {
		t.Fatalf("fee coin %q, want %q", coin, want)
	}
}
