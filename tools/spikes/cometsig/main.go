// Spike S3: rebuild CometBFT vote sign-bytes for a real commit, verify every
// signature with ZIP-215 Ed25519, and check the header hash. Prints one vote's
// sign-bytes field by field so an on-chain encoder can be matched exactly.
// Usage: cometsig <rpc-url> <height>
package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strconv"

	"github.com/cometbft/cometbft/crypto/ed25519"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	"github.com/cometbft/cometbft/types"
)

func main() {
	if err := run(os.Args[1], os.Args[2]); err != nil {
		slog.Error("cometsig failed", "err", err)
		os.Exit(1)
	}
}

func run(rpc, hs string) error {
	h, err := strconv.ParseInt(hs, 10, 64)
	if err != nil {
		return fmt.Errorf("height: %w", err)
	}
	c, err := rpchttp.New(rpc, "/websocket")
	if err != nil {
		return fmt.Errorf("rpc client: %w", err)
	}
	ctx := context.Background()
	com, err := c.Commit(ctx, &h)
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	vals, err := c.Validators(ctx, &h, nil, nil)
	if err != nil {
		return fmt.Errorf("validators: %w", err)
	}
	header, commit := com.SignedHeader.Header, com.SignedHeader.Commit
	valSet := types.NewValidatorSet(vals.Validators)

	if got := header.Hash(); !equal(got, commit.BlockID.Hash) {
		return fmt.Errorf("header hash %X != commit block id %X", got, commit.BlockID.Hash)
	}
	if !equal(valSet.Hash(), header.ValidatorsHash) {
		return fmt.Errorf("validator set hash mismatch")
	}
	fmt.Printf("height %d chain %s: header.Hash() == commit.BlockID.Hash (%X)\n", h, header.ChainID, commit.BlockID.Hash)
	fmt.Printf("validator set hash matches header (%d validators)\n", valSet.Size())

	signed := 0
	for i, sig := range commit.Signatures {
		if sig.BlockIDFlag != types.BlockIDFlagCommit {
			continue
		}
		_, val := valSet.GetByAddress(sig.ValidatorAddress)
		if val == nil {
			return fmt.Errorf("sig %d: unknown validator", i)
		}
		pk, ok := val.PubKey.(ed25519.PubKey)
		if !ok {
			return fmt.Errorf("sig %d: key type %T, want ed25519", i, val.PubKey)
		}
		msg := commit.VoteSignBytes(header.ChainID, int32(i))
		if !pk.VerifySignature(msg, sig.Signature) {
			return fmt.Errorf("sig %d: signature invalid", i)
		}
		if i == 0 {
			fmt.Printf("vote 0 sign-bytes (%d bytes): %s\n", len(msg), hex.EncodeToString(msg))
			fmt.Printf("vote 0 timestamp %s\n", sig.Timestamp.UTC().Format("2006-01-02T15:04:05.000000000Z"))
		}
		bad := append([]byte{}, sig.Signature...)
		bad[10] ^= 1
		if pk.VerifySignature(msg, bad) {
			return fmt.Errorf("sig %d: negative control verified", i)
		}
		signed++
	}
	if err := valSet.VerifyCommitLight(header.ChainID, commit.BlockID, h, commit); err != nil {
		return fmt.Errorf("VerifyCommitLight: %w", err)
	}
	fmt.Printf("VERIFIED: %d/%d signatures (ZIP-215 Ed25519) over CanonicalVote sign-bytes; VerifyCommitLight ok; tampered signatures rejected\n",
		signed, len(commit.Signatures))
	return nil
}

func equal(a, b []byte) bool { return hex.EncodeToString(a) == hex.EncodeToString(b) }
