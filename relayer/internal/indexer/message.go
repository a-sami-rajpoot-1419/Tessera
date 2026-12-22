package indexer

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/crypto"
)

// MessageVersion is the only protocol version (SPEC §4.3).
const MessageVersion = 1

// maxPayload is the payload size limit (SPEC §4.3).
const maxPayload = 1024

// Message is a cross-chain message (SPEC §4.3).
type Message struct {
	Version   uint8
	SrcDomain [32]byte
	SrcApp    [32]byte
	Nonce     uint64
	DstDomain [32]byte
	DstApp    [32]byte
	Payload   []byte
}

// ID is keccak256 of the ABI encoding of the seven static values (SPEC §4.4).
func (m Message) ID() [32]byte {
	pre := make([]byte, 0, 7*32)
	word := func(b []byte) { pre = append(pre, make([]byte, 32-len(b))...); pre = append(pre, b...) }
	word([]byte{m.Version})
	word(m.SrcDomain[:])
	word(m.SrcApp[:])
	word(new(big.Int).SetUint64(m.Nonce).Bytes())
	word(m.DstDomain[:])
	word(m.DstApp[:])
	word(crypto.Keccak256(m.Payload))
	return crypto.Keccak256Hash(pre)
}

// check validates what the contracts guarantee for every message they emit.
func (m Message) check(id [32]byte) error {
	if m.Version != MessageVersion {
		return fmt.Errorf("message version %d, expected %d", m.Version, MessageVersion)
	}
	if len(m.Payload) > maxPayload {
		return fmt.Errorf("payload is %d bytes, the limit is %d", len(m.Payload), maxPayload)
	}
	if got := m.ID(); got != id {
		return fmt.Errorf("event id %x does not match the message's computed id %x", id, got)
	}
	return nil
}

// TransferPayload is the tUSDC payload (SPEC §8.2).
type TransferPayload struct {
	Recipient []byte
	Amount    *big.Int
	Fee       *big.Int
}

var maxAmount = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))

// DecodeTransfer parses abi.encode(uint8 recipientLength, bytes32 recipient, uint256
// amount, uint256 fee) and checks the bounds the source app enforces.
func DecodeTransfer(p []byte) (TransferPayload, error) {
	if len(p) != 128 {
		return TransferPayload{}, fmt.Errorf("transfer payload is %d bytes, expected 128", len(p))
	}
	for _, b := range p[:31] {
		if b != 0 {
			return TransferPayload{}, errors.New("recipient length is not a uint8")
		}
	}
	n := int(p[31])
	if n != 20 && n != 32 {
		return TransferPayload{}, fmt.Errorf("recipient length %d, expected 20 or 32", n)
	}
	for _, b := range p[32+n : 64] {
		if b != 0 {
			return TransferPayload{}, errors.New("recipient padding is not zero")
		}
	}
	t := TransferPayload{
		Recipient: append([]byte(nil), p[32:32+n]...),
		Amount:    new(big.Int).SetBytes(p[64:96]),
		Fee:       new(big.Int).SetBytes(p[96:128]),
	}
	cap100 := new(big.Int).Quo(t.Amount, big.NewInt(100))
	switch {
	case t.Amount.Sign() == 0 || t.Amount.Cmp(maxAmount) > 0:
		return TransferPayload{}, fmt.Errorf("amount %s is out of range", t.Amount)
	case t.Fee.Cmp(cap100) > 0:
		return TransferPayload{}, fmt.Errorf("fee %s exceeds 1%% of %s", t.Fee, t.Amount)
	}
	return t, nil
}
