package tendermint

import (
	"errors"
	"fmt"

	"github.com/cometbft/cometbft/crypto/ed25519"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/cometbft/cometbft/types"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"google.golang.org/protobuf/encoding/protowire"
)

// SignBytes rebuilds the CanonicalVote sign-bytes of signature index of a submission exactly
// as TendermintLightClient.challengeSignature does (SPEC §6.4). The submitter chooses the
// values, and the contract encodes any of them, so this must too: CometBFT's own encoder
// refuses heights, rounds and times no validator can sign, and a forged header using one would
// go unchallenged. The tests hold it to CometBFT's encoder and to the contract's.
func SignBytes(sub contracts.HeaderSubmission, index int) ([]byte, error) {
	sigs := sub.Commit.Signatures
	if index < 0 || index >= len(sigs) {
		return nil, fmt.Errorf("signature %d out of range", index)
	}
	if sigs[index].Flag != uint8(types.BlockIDFlagCommit) {
		return nil, fmt.Errorf("signature %d is not a commit vote", index)
	}
	parts := varintField(nil, 1, uint64(sub.Commit.PartsTotal))
	parts = bytesField(parts, 2, sub.Commit.PartsHash[:])
	block := bytesField(nil, 1, sub.Commit.BlockHash[:])
	block = bytesField(block, 2, parts)
	at := varintField(nil, 1, sigs[index].TimeSeconds)
	at = varintField(at, 2, uint64(sigs[index].TimeNanos))

	vote := varintField(nil, 1, uint64(cmtproto.PrecommitType))
	vote = fixed64Field(vote, 2, sub.Header.Height)
	if sub.Commit.Round != 0 {
		vote = fixed64Field(vote, 3, uint64(sub.Commit.Round))
	}
	vote = bytesField(vote, 4, block)
	vote = bytesField(vote, 5, at)
	vote = bytesField(vote, 6, sub.Header.ChainId)
	return protowire.AppendBytes(nil, vote), nil
}

// varintField appends a varint field, omitted when zero as proto3 does.
func varintField(b []byte, num protowire.Number, v uint64) []byte {
	if v == 0 {
		return b
	}
	return protowire.AppendVarint(protowire.AppendTag(b, num, protowire.VarintType), v)
}

func fixed64Field(b []byte, num protowire.Number, v uint64) []byte {
	return protowire.AppendFixed64(protowire.AppendTag(b, num, protowire.Fixed64Type), v)
}

func bytesField(b []byte, num protowire.Number, v []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, num, protowire.BytesType), v)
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
