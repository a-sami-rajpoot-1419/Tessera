// Spike S4b: check that go-ethereum re-encodes a live Sepolia execution header
// so that keccak256(RLP) equals the block hash the beacon chain finalized, and
// that the state root is the header's 4th RLP field.
// Usage: ethheader <rpc-url> <block-hash>
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rlp"
)

func main() {
	if err := run(os.Args[1], os.Args[2]); err != nil {
		slog.Error("ethheader failed", "err", err)
		os.Exit(1)
	}
}

func run(rpc, hash string) error {
	c, err := ethclient.Dial(rpc)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	want := common.HexToHash(hash)
	h, err := c.HeaderByHash(context.Background(), want)
	if err != nil {
		return fmt.Errorf("header: %w", err)
	}
	raw, err := rlp.EncodeToBytes(h)
	if err != nil {
		return fmt.Errorf("rlp: %w", err)
	}
	got := crypto.Keccak256Hash(raw)
	var fields []rlp.RawValue
	if err := rlp.DecodeBytes(raw, &fields); err != nil {
		return fmt.Errorf("decode list: %w", err)
	}
	var stateRoot common.Hash
	if err := rlp.DecodeBytes(fields[3], &stateRoot); err != nil {
		return fmt.Errorf("decode field 3: %w", err)
	}
	fmt.Printf("block %d: %d RLP fields, %d bytes\n", h.Number.Uint64(), len(fields), len(raw))
	fmt.Printf("keccak256(rlp) = %s\nfinalized hash = %s\n", got.Hex(), want.Hex())
	fmt.Printf("rlp field[3] = %s, header.Root = %s\n", stateRoot.Hex(), h.Root.Hex())
	if got != want || stateRoot != h.Root {
		return fmt.Errorf("MISMATCH")
	}
	fmt.Println("VERIFIED: re-encoded header hashes to the finalized execution block hash; state root is field 3")
	return nil
}
