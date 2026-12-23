// Package cosmwasm signs and submits CosmWasm execute transactions to Neutron. It
// encodes the protobuf messages directly (no cosmos-sdk dependency) and talks to the
// node over CometBFT RPC: the account and gas simulation through ABCI queries, then
// broadcast and inclusion.
package cosmwasm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/btcsuite/btcd/btcec/v2"
	btcecdsa "github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"github.com/btcsuite/btcd/btcutil/bech32"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtsecp256k1 "github.com/cometbft/cometbft/crypto/secp256k1"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"google.golang.org/protobuf/encoding/protowire"
)

// Node is what the signer needs from a CometBFT RPC client (*cosmos.Client).
type Node interface {
	ChainID() string
	ABCIQuery(ctx context.Context, path string, data []byte, height int64, prove bool) (*abci.ResponseQuery, error)
	BroadcastTxSync(ctx context.Context, tx []byte) ([32]byte, error)
	WaitTx(ctx context.Context, hash [32]byte, timeout time.Duration) (cosmos.Tx, error)
}

const (
	// gasAdjustment multiplies the simulated gas: execution can differ slightly from simulation.
	gasAdjustNum, gasAdjustDen = 13, 10
	// maxGas bounds one transaction (creating the light client, the
	// largest, measured 3.14M). dorado-1 refuses more, its block gas limit (SPEC §2.1).
	maxGas = 6_000_000
	// inclusionTimeout bounds waiting for a broadcast transaction to land in a block.
	inclusionTimeout = time.Minute
)

// Signer signs and submits transactions from one secp256k1 account. Transactions from one
// Signer are serialized, so their sequence numbers never collide.
type Signer struct {
	node    Node
	chain   deployments.CosmosChain // address prefix, fee denom and gas price
	privKey *btcec.PrivateKey
	address string
	mu      sync.Mutex
}

// NewSigner loads a hex-encoded 32-byte secp256k1 private key (with or without 0x) for an
// account on chain.
func NewSigner(node Node, chain deployments.CosmosChain, privKeyHex string) (*Signer, error) {
	if len(privKeyHex) > 2 && privKeyHex[:2] == "0x" {
		privKeyHex = privKeyHex[2:]
	}
	b, err := hex.DecodeString(privKeyHex)
	if err != nil || len(b) != 32 {
		return nil, errors.New("neutron key: expected 32 bytes of hex") // never echo the key
	}
	priv, pub := btcec.PrivKeyFromBytes(b)
	addr, err := cosmosAddress(pub.SerializeCompressed(), chain.Bech32Prefix)
	if err != nil {
		return nil, err
	}
	return &Signer{node: node, chain: chain, privKey: priv, address: addr}, nil
}

// Address is the signer's bech32 account address.
func (s *Signer) Address() string { return s.address }

// Execute runs MsgExecuteContract(contract, msg) with no funds: it simulates to size the
// gas (a contract error surfaces here, before anything is broadcast), signs, broadcasts
// and waits for inclusion. It returns the included transaction.
func (s *Signer) Execute(ctx context.Context, contract string, msg []byte) (cosmos.Tx, error) {
	return s.submit(ctx, "/cosmwasm.wasm.v1.MsgExecuteContract", encodeMsgExecuteContract(s.address, contract, msg))
}

// submit sends one message in a transaction of its own.
func (s *Signer) submit(ctx context.Context, typeURL string, msg []byte) (cosmos.Tx, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	accNum, seq, err := s.account(ctx)
	if err != nil {
		return cosmos.Tx{}, err
	}
	body := encodeTxBody(typeURL, msg)
	used, err := s.simulate(ctx, body, accNum, seq)
	if err != nil {
		return cosmos.Tx{}, err
	}
	gas := used * gasAdjustNum / gasAdjustDen
	if gas > maxGas {
		return cosmos.Tx{}, fmt.Errorf("neutron transaction needs %d gas, above the %d limit", gas, maxGas)
	}
	raw := s.sign(body, accNum, seq, gas)
	hash, err := s.node.BroadcastTxSync(ctx, raw)
	if err != nil {
		return cosmos.Tx{}, err
	}
	slog.Debug("neutron tx broadcast", "hash", fmt.Sprintf("%X", hash), "type", typeURL, "gas", gas)
	return s.node.WaitTx(ctx, hash, inclusionTimeout)
}

func (s *Signer) sign(body []byte, accNum, seq, gas uint64) []byte {
	pubAny := encodeAny("/cosmos.crypto.secp256k1.PubKey", encodeSecp256k1PubKey(s.privKey.PubKey().SerializeCompressed()))
	authInfo := encodeAuthInfo(pubAny, seq, encodeFee(s.chain, gas))
	doc := encodeSignDoc(body, authInfo, s.node.ChainID(), accNum, seq)
	h := sha256.Sum256(doc)
	return encodeTxRaw(body, authInfo, compactSig(btcecdsa.Sign(s.privKey, h[:])))
}

// account reads the signer's account number and sequence (cosmos.auth.v1beta1.Query/Account).
func (s *Signer) account(ctx context.Context) (accNum, seq uint64, err error) {
	var req []byte
	req = appendField(req, 1, []byte(s.address))
	res, err := s.node.ABCIQuery(ctx, "/cosmos.auth.v1beta1.Query/Account", req, 0, false)
	if err != nil {
		return 0, 0, fmt.Errorf("neutron account %s: %w", s.address, err)
	}
	anyMsg, err := field(res.Value, 1)
	if err != nil {
		return 0, 0, fmt.Errorf("neutron account: %w", err)
	}
	base, err := field(anyMsg, 2)
	if err != nil {
		return 0, 0, fmt.Errorf("neutron account: %w", err)
	}
	return varint(base, 3), varint(base, 4), nil
}

// simulate returns the gas a transaction would use (cosmos.tx.v1beta1.Service/Simulate).
// Simulation does not check the signature, but the sequence must be right.
func (s *Signer) simulate(ctx context.Context, body []byte, accNum, seq uint64) (uint64, error) {
	var req []byte
	req = appendField(req, 2, s.sign(body, accNum, seq, maxGas))
	res, err := s.node.ABCIQuery(ctx, "/cosmos.tx.v1beta1.Service/Simulate", req, 0, false)
	if err != nil {
		return 0, fmt.Errorf("neutron simulate: %w", err)
	}
	info, err := field(res.Value, 1)
	if err != nil {
		return 0, fmt.Errorf("neutron simulate: %w", err)
	}
	used := varint(info, 2)
	if used == 0 {
		return 0, errors.New("neutron simulate: no gas used reported")
	}
	return used, nil
}

// field returns the first length-delimited field num of a protobuf message.
func field(b []byte, num protowire.Number) ([]byte, error) {
	for len(b) > 0 {
		n, typ, l := protowire.ConsumeTag(b)
		if l < 0 {
			return nil, protowire.ParseError(l)
		}
		b = b[l:]
		l = protowire.ConsumeFieldValue(n, typ, b)
		if l < 0 {
			return nil, protowire.ParseError(l)
		}
		if n == num && typ == protowire.BytesType {
			v, _ := protowire.ConsumeBytes(b)
			return v, nil
		}
		b = b[l:]
	}
	return nil, fmt.Errorf("field %d not present", num)
}

// varint returns varint field num of a protobuf message, or 0 when absent (proto3 default).
func varint(b []byte, num protowire.Number) uint64 {
	for len(b) > 0 {
		n, typ, l := protowire.ConsumeTag(b)
		if l < 0 {
			return 0
		}
		b = b[l:]
		if n == num && typ == protowire.VarintType {
			v, _ := protowire.ConsumeVarint(b)
			return v
		}
		l = protowire.ConsumeFieldValue(n, typ, b)
		if l < 0 {
			return 0
		}
		b = b[l:]
	}
	return 0
}

// ─── Protobuf helpers ────────────────────────────────────────────────────────

// appendField appends a length-delimited (bytes/string) field.
func appendField(b []byte, fieldNum uint32, data []byte) []byte {
	b = protowire.AppendTag(b, protowire.Number(fieldNum), protowire.BytesType)
	b = protowire.AppendBytes(b, data)
	return b
}

// appendVarintField appends a varint field.
func appendVarintField(b []byte, fieldNum uint32, v uint64) []byte {
	b = protowire.AppendTag(b, protowire.Number(fieldNum), protowire.VarintType)
	b = protowire.AppendVarint(b, v)
	return b
}

// encodeMsgExecuteContract encodes a cosmwasm.wasm.v1.MsgExecuteContract.
// field 1: sender (string), field 2: contract (string), field 3: msg (bytes).
func encodeMsgExecuteContract(sender, contract string, msg []byte) []byte {
	var b []byte
	b = appendField(b, 1, []byte(sender))
	b = appendField(b, 2, []byte(contract))
	b = appendField(b, 3, msg)
	return b
}

// encodeAny encodes a google.protobuf.Any{type_url, value}.
func encodeAny(typeURL string, value []byte) []byte {
	var b []byte
	b = appendField(b, 1, []byte(typeURL))
	b = appendField(b, 2, value)
	return b
}

// encodeTxBody encodes a cosmos.tx.v1beta1.TxBody with a single Any message.
func encodeTxBody(typeURL string, msgBytes []byte) []byte {
	anyBytes := encodeAny(typeURL, msgBytes)
	var b []byte
	b = appendField(b, 1, anyBytes) // messages field
	return b
}

// encodeSecp256k1PubKey encodes a cosmos.crypto.secp256k1.PubKey.
func encodeSecp256k1PubKey(compressedKey []byte) []byte {
	var b []byte
	b = appendField(b, 1, compressedKey)
	return b
}

// encodeModeInfoSingle encodes ModeInfo{Single{SIGN_MODE_DIRECT}}.
func encodeModeInfoSingle() []byte {
	// Single{mode: 1 (SIGN_MODE_DIRECT)}
	var single []byte
	single = appendVarintField(single, 1, 1)
	var b []byte
	b = appendField(b, 1, single) // oneof sum: single
	return b
}

// encodeSignerInfo encodes a SignerInfo.
func encodeSignerInfo(pubKeyAny []byte, seq uint64) []byte {
	var b []byte
	b = appendField(b, 1, pubKeyAny)
	b = appendField(b, 2, encodeModeInfoSingle())
	b = appendVarintField(b, 3, seq)
	return b
}

// encodeFee encodes a Fee: the gas limit, and its price in the chain's fee denom.
func encodeFee(chain deployments.CosmosChain, gasLimit uint64) []byte {
	var coin []byte
	coin = appendField(coin, 1, []byte(chain.FeeDenom))
	coin = appendField(coin, 2, []byte(strconv.FormatUint(chain.GasPrice.Fee(gasLimit), 10)))
	var b []byte
	b = appendField(b, 1, coin)
	b = appendVarintField(b, 2, gasLimit)
	return b
}

// encodeAuthInfo encodes AuthInfo with one signer and a fee.
func encodeAuthInfo(pubKeyAny []byte, seq uint64, fee []byte) []byte {
	var b []byte
	b = appendField(b, 1, encodeSignerInfo(pubKeyAny, seq))
	b = appendField(b, 2, fee)
	return b
}

// encodeSignDoc encodes a SignDoc for SIGN_MODE_DIRECT.
//
// Cosmos SDK ≥0.40 (Stargate) `cosmos.tx.v1beta1.SignDoc` has exactly four
// fields: body_bytes (1), auth_info_bytes (2), chain_id (3), account_number
// (4). Sequence lives in AuthInfo (and is therefore implicitly bound via
// the auth_info_bytes hash). Adding a phantom `sequence = 5` here, as the
// initial P-6 sketch did, gives Cosmos a SignDoc whose bytes don't match
// what its own SignDoc.Marshal() produces — so SHA256(signedBytes) ≠
// SHA256(verifierBytes) and ECDSA verification reports the generic
// "signature verification failed" / "unable to verify single signer
// signature" error. Pion-1 surfaced this once a node-version upgrade made
// the verification path stricter; before that, the chain happened to be
// lenient about the trailing varint.
//
// The `sequence` parameter is kept on the function signature so callers
// don't have to be re-plumbed; it is intentionally unused in the encoded
// bytes — the binding to the signer's sequence happens via auth_info_bytes.
func encodeSignDoc(bodyBytes, authInfoBytes []byte, chainID string, accountNumber, _ uint64) []byte {
	var b []byte
	b = appendField(b, 1, bodyBytes)
	b = appendField(b, 2, authInfoBytes)
	b = appendField(b, 3, []byte(chainID))
	b = appendVarintField(b, 4, accountNumber)
	return b
}

// encodeTxRaw encodes a TxRaw (the broadcast format).
func encodeTxRaw(bodyBytes, authInfoBytes, sigBytes []byte) []byte {
	var b []byte
	b = appendField(b, 1, bodyBytes)
	b = appendField(b, 2, authInfoBytes)
	b = appendField(b, 3, sigBytes)
	return b
}

// compactSig converts a btcec ECDSA signature to 64-byte (R||S) compact form.
// Cosmos uses raw 64-byte compact signatures, not DER encoding.
// Uses R() and S() scalar accessors to avoid DER parsing edge-cases.
func compactSig(sig *btcecdsa.Signature) []byte {
	r := sig.R()
	s := sig.S()
	rBytes := r.Bytes()
	sBytes := s.Bytes()
	out := make([]byte, 64)
	copy(out[:32], rBytes[:])
	copy(out[32:], sBytes[:])
	return out
}

// ─── Address derivation ────────────────────────────────────────────────────

// cosmosAddress derives a bech32 account address from a compressed secp256k1
// public key: bech32(prefix, RIPEMD-160(SHA-256(pubkey))), per the Cosmos SDK
// account address scheme.
func cosmosAddress(compressedPubKey []byte, prefix string) (string, error) {
	// PubKey.Address panics on a wrong length; reject it as an error instead.
	if len(compressedPubKey) != cmtsecp256k1.PubKeySize {
		return "", fmt.Errorf("cosmosAddress: public key is %d bytes, want %d", len(compressedPubKey), cmtsecp256k1.PubKeySize)
	}
	addr := cmtsecp256k1.PubKey(compressedPubKey).Address()
	encoded, err := bech32.EncodeFromBase256(prefix, addr)
	if err != nil {
		return "", fmt.Errorf("cosmosAddress: %w", err)
	}
	return encoded, nil
}
