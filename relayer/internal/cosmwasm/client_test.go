package cosmwasm

import (
	"encoding/hex"
	"testing"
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
