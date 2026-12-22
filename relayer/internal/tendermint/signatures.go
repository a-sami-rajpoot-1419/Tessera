package tendermint

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/cometbft/cometbft/crypto/ed25519"
	"github.com/cometbft/cometbft/types"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

// SignBytes rebuilds the CanonicalVote sign-bytes of signature index of a submission, as
// TendermintLightClient.challengeSignature does (SPEC §6.4), using CometBFT's own encoder.
func SignBytes(sub contracts.HeaderSubmission, index int) ([]byte, error) {
	sigs := sub.Commit.Signatures
	if index < 0 || index >= len(sigs) {
		return nil, fmt.Errorf("signature %d out of range", index)
	}
	if sigs[index].Flag != uint8(types.BlockIDFlagCommit) {
		return nil, fmt.Errorf("signature %d is not a commit vote", index)
	}
	if sub.Header.Height > math.MaxInt64 || sub.Commit.Round > math.MaxInt32 ||
		sigs[index].TimeSeconds > math.MaxInt64 {
		return nil, errors.New("submission values out of range")
	}
	commit := &types.Commit{
		Height: int64(sub.Header.Height),
		Round:  int32(sub.Commit.Round),
		BlockID: types.BlockID{
			Hash:          sub.Commit.BlockHash[:],
			PartSetHeader: types.PartSetHeader{Total: sub.Commit.PartsTotal, Hash: sub.Commit.PartsHash[:]},
		},
		Signatures: make([]types.CommitSig, len(sigs)),
	}
	commit.Signatures[index] = types.CommitSig{
		BlockIDFlag: types.BlockIDFlagCommit,
		Timestamp:   time.Unix(int64(sigs[index].TimeSeconds), int64(sigs[index].TimeNanos)).UTC(),
		Signature:   sigs[index].Signature,
	}
	return commit.VoteSignBytes(string(sub.Header.ChainId), int32(index)), nil // #nosec G115 -- index < len
}

// InvalidSignatures returns the indexes of commit votes in sub whose Ed25519 signature
// does not verify. CometBFT's verifier implements ZIP-215, as the contract does (A-6), so
// an index returned here is exactly one a challenge proves invalid.
func InvalidSignatures(sub contracts.HeaderSubmission) ([]int, error) {
	if len(sub.Validators) != len(sub.Commit.Signatures) {
		return nil, errors.New("validators and signatures differ in length")
	}
	var bad []int
	for i, cs := range sub.Commit.Signatures {
		if cs.Flag != uint8(types.BlockIDFlagCommit) {
			continue
		}
		msg, err := SignBytes(sub, i)
		if err != nil {
			return nil, err
		}
		pub := ed25519.PubKey(sub.Validators[i].PubKey[:])
		if !pub.VerifySignature(msg, cs.Signature) {
			bad = append(bad, i)
		}
	}
	return bad, nil
}
