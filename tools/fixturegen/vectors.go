package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"math/big"
	"path/filepath"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/crypto"
)

// Test vectors for SPEC.md §4 and §5. They are computed here with
// go-ethereum's ABI encoder, independently of the Solidity and Rust
// implementations, which must both reproduce them. Output is deterministic
// (no timestamps) so CI can regenerate the files and fail on any diff.

// OutboxStorageBase is the ERC-7201 base of the Sepolia Outbox namespace
// "tessera.storage.Outbox" (SPEC §5.1). It is recomputed in vectorsOutboxBase
// and checked against this constant.
const OutboxStorageBase = "4b64ee5fb91616de713c69291232571dc49e68e781e8e6926d50f69c030d5300"

type vectorProvenance struct {
	Tool        string `json:"tool"`
	Spec        string `json:"spec"`
	Description string `json:"description"`
}

type vectorMessage struct {
	Version   uint8  `json:"version"`
	SrcDomain string `json:"src_domain"`
	SrcApp    string `json:"src_app"`
	Nonce     string `json:"nonce"`
	DstDomain string `json:"dst_domain"`
	DstApp    string `json:"dst_app"`
	Payload   string `json:"payload"`
}

type messageCase struct {
	Name     string        `json:"name"`
	Message  vectorMessage `json:"message"`
	Preimage string        `json:"preimage"`
	ID       string        `json:"id"`
	// Commitment locations for this ID (SPEC §5).
	SepoliaSlot     string `json:"sepolia_slot"`
	SepoliaTrieKey  string `json:"sepolia_storage_trie_key"`
	NeutronStoreKey string `json:"neutron_store_key"`
	NeutronIavlKey  string `json:"neutron_iavl_key"`
}

type payloadCase struct {
	Name            string `json:"name"`
	RecipientLength uint8  `json:"recipient_length"`
	Recipient       string `json:"recipient"`
	Amount          string `json:"amount"`
	Fee             string `json:"fee"`
	Payload         string `json:"payload"`
}

type domainCase struct {
	CAIP2  string `json:"caip2"`
	Domain string `json:"domain"`
}

type vectorFile struct {
	Provenance        vectorProvenance `json:"provenance"`
	OutboxStorageBase string           `json:"outbox_storage_base"`
	NeutronOutbox     string           `json:"neutron_outbox"`
	Domains           []domainCase     `json:"domains"`
	Messages          []messageCase    `json:"messages"`
	Payloads          []payloadCase    `json:"payloads"`
}

func mustType(t string) abi.Type {
	ty, err := abi.NewType(t, "", nil)
	if err != nil {
		panic(fmt.Sprintf("abi type %s: %v", t, err)) // static input: a programming error
	}
	return ty
}

func args(types ...string) abi.Arguments {
	out := make(abi.Arguments, len(types))
	for i, t := range types {
		out[i] = abi.Argument{Type: mustType(t)}
	}
	return out
}

func b32(b []byte) [32]byte {
	var out [32]byte
	copy(out[:], b)
	return out
}

func domain(caip2 string) [32]byte { return b32(crypto.Keccak256([]byte(caip2))) }

// evmApp left-pads a 20-byte address to 32 bytes (SPEC §4.2).
func evmApp(addrHex string) [32]byte {
	var out [32]byte
	a, _ := hex.DecodeString(addrHex)
	copy(out[12:], a)
	return out
}

func vectorsOutboxBase() ([]byte, error) {
	inner := new(big.Int).SetBytes(crypto.Keccak256([]byte("tessera.storage.Outbox")))
	inner.Sub(inner, big.NewInt(1))
	enc, err := args("uint256").Pack(inner)
	if err != nil {
		return nil, err
	}
	base := crypto.Keccak256(enc)
	base[31] = 0
	if hex.EncodeToString(base) != OutboxStorageBase {
		return nil, fmt.Errorf("ERC-7201 base %x does not match the spec constant", base)
	}
	return base, nil
}

// deterministicBytes gives n reproducible pseudo-random bytes.
func deterministicBytes(label string, n int) []byte {
	out := make([]byte, 0, n)
	for i := 0; len(out) < n; i++ {
		h := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", label, i)))
		out = append(out, h[:]...)
	}
	return out[:n]
}

func tusdcPayload(recipientLen uint8, recipient []byte, amount, fee *big.Int) ([]byte, error) {
	return args("uint8", "bytes32", "uint256", "uint256").Pack(recipientLen, b32(recipient), amount, fee)
}

func buildVectors() (*vectorFile, error) {
	base, err := vectorsOutboxBase()
	if err != nil {
		return nil, err
	}
	sepolia, neutron := domain("eip155:11155111"), domain("cosmos:pion-1")
	vault := evmApp("5fbdb2315678afecb367f032d93f642f64180aa3")
	mint := b32(deterministicBytes("bridge-mint-address", 32))
	neutronOutbox := deterministicBytes("neutron-outbox-address", 32)

	big1e18 := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	amount := new(big.Int).Mul(big.NewInt(250), big1e18)
	fee := new(big.Int).Div(amount, big.NewInt(100))
	maxU128 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))

	evmRecipient, _ := hex.DecodeString("70997970c51812dc3a010c7d01b50e0d17dc79c8")
	cosmosRecipient := deterministicBytes("neutron-user", 20)
	contractRecipient := deterministicBytes("neutron-contract", 32)

	vf := &vectorFile{
		Provenance: vectorProvenance{
			Tool:        Version,
			Spec:        "SPEC.md §4-§5, §8.2",
			Description: "Computed with go-ethereum's ABI encoder and keccak. Regenerate: go run ./fixturegen vectors -out ../test-vectors",
		},
		OutboxStorageBase: "0x" + hex.EncodeToString(base),
		NeutronOutbox:     "0x" + hex.EncodeToString(neutronOutbox),
	}
	for _, c := range []string{"eip155:11155111", "cosmos:pion-1", "eip155:31337", "cosmos:tessera-local-1"} {
		d := domain(c)
		vf.Domains = append(vf.Domains, domainCase{CAIP2: c, Domain: "0x" + hex.EncodeToString(d[:])})
	}

	type pc struct {
		name   string
		rlen   uint8
		rcpt   []byte
		amount *big.Int
		fee    *big.Int
	}
	payloads := []pc{
		{"to_neutron_account", 20, cosmosRecipient, amount, fee},
		{"to_neutron_contract", 32, contractRecipient, amount, big.NewInt(0)},
		{"to_sepolia_account", 20, evmRecipient, amount, fee},
		{"max_amount", 20, evmRecipient, maxU128, new(big.Int).Div(maxU128, big.NewInt(100))},
		{"one_unit_no_fee", 20, evmRecipient, big.NewInt(1), big.NewInt(0)},
	}
	encoded := map[string][]byte{}
	for _, p := range payloads {
		enc, err := tusdcPayload(p.rlen, p.rcpt, p.amount, p.fee)
		if err != nil {
			return nil, fmt.Errorf("payload %s: %w", p.name, err)
		}
		encoded[p.name] = enc
		rcpt := b32(p.rcpt) // left-aligned, zero-padded on the right (SPEC §8.2)
		vf.Payloads = append(vf.Payloads, payloadCase{
			Name: p.name, RecipientLength: p.rlen, Recipient: hx(rcpt[:]),
			Amount: p.amount.String(), Fee: p.fee.String(), Payload: "0x" + hex.EncodeToString(enc),
		})
	}

	type mc struct {
		name           string
		src, dst       [32]byte
		srcApp, dstApp [32]byte
		nonce          uint64
		payload        []byte
	}
	msgs := []mc{
		{"sepolia_to_neutron", sepolia, neutron, vault, mint, 0, encoded["to_neutron_account"]},
		{"neutron_to_sepolia", neutron, sepolia, mint, vault, 7, encoded["to_sepolia_account"]},
		{"empty_payload", sepolia, neutron, vault, mint, 1, []byte{}},
		{"max_nonce", neutron, sepolia, mint, vault, ^uint64(0), encoded["one_unit_no_fee"]},
		{"max_payload_1024", sepolia, neutron, vault, mint, 42, deterministicBytes("max-payload", 1024)},
	}
	idArgs := args("uint8", "bytes32", "bytes32", "uint64", "bytes32", "bytes32", "bytes32")
	slotArgs := args("bytes32", "bytes32")
	for _, m := range msgs {
		pre, err := idArgs.Pack(uint8(1), m.src, m.srcApp, m.nonce, m.dst, m.dstApp, b32(crypto.Keccak256(m.payload)))
		if err != nil {
			return nil, fmt.Errorf("message %s: %w", m.name, err)
		}
		id := crypto.Keccak256(pre)
		slotPre, err := slotArgs.Pack(b32(id), b32(base))
		if err != nil {
			return nil, err
		}
		slot := crypto.Keccak256(slotPre)
		store := append([]byte{0x01}, id...)
		iavl := append(append([]byte{0x03}, neutronOutbox...), store...)
		vf.Messages = append(vf.Messages, messageCase{
			Name: m.name,
			Message: vectorMessage{
				Version: 1, SrcDomain: hx(m.src[:]), SrcApp: hx(m.srcApp[:]), Nonce: fmt.Sprint(m.nonce),
				DstDomain: hx(m.dst[:]), DstApp: hx(m.dstApp[:]), Payload: hx(m.payload),
			},
			Preimage: hx(pre), ID: hx(id),
			SepoliaSlot: hx(slot), SepoliaTrieKey: hx(crypto.Keccak256(slot)),
			NeutronStoreKey: hx(store), NeutronIavlKey: hx(iavl),
		})
	}
	return vf, nil
}

func hx(b []byte) string { return "0x" + hex.EncodeToString(b) }

func cmdVectors(argv []string) error {
	fs := flag.NewFlagSet("vectors", flag.ContinueOnError)
	out := fs.String("out", "", "output directory")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *out == "" {
		return fmt.Errorf("vectors: -out is required")
	}
	vf, err := buildVectors()
	if err != nil {
		return fmt.Errorf("vectors: %w", err)
	}
	if err := writeJSON(filepath.Join(*out, "messages.json"), vf); err != nil {
		return err
	}
	ev, err := buildEd25519Vectors()
	if err != nil {
		return fmt.Errorf("vectors: ed25519: %w", err)
	}
	return writeJSON(filepath.Join(*out, "ed25519.json"), ev)
}
