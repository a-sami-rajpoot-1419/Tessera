// Package tendermint builds and checks what the Sepolia light client of Neutron consumes:
// header submissions (SPEC §6.2), the CometBFT vote sign-bytes a challenge verifies
// (SPEC §6.4), and ICS23 proofs of outbox commitments (SPEC §5.3). It is the reference
// encoder: tools/fixturegen writes the contract test fixtures with it.
package tendermint

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"

	"github.com/cometbft/cometbft/crypto/merkle"
	cmtmath "github.com/cometbft/cometbft/libs/math"
	"github.com/cometbft/cometbft/types"
	gogotypes "github.com/cosmos/gogoproto/types"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

// TrustLevel is the overlap a non-adjacent header needs with the trusted validator set
// (SPEC §6.2 check 7).
var TrustLevel = cmtmath.Fraction{Numerator: 1, Denominator: 3}

// Verify checks a signed header the way the contract will, plus the signatures the
// contract only checks on challenge: the commit is a 2/3 quorum of vals, and, when the
// header is not adjacent to the trusted one, more than 1/3 of trustedNext signed it.
// A relayer that submits only verified headers can never be slashed.
func Verify(trustedHeight int64, trustedNextValidatorsHash []byte, sh *types.SignedHeader,
	vals, trustedNext *types.ValidatorSet,
) error {
	if sh.Height <= trustedHeight {
		return fmt.Errorf("header %d is not above trusted height %d", sh.Height, trustedHeight)
	}
	if !bytes.Equal(vals.Hash(), sh.ValidatorsHash) {
		return errors.New("validator set does not match the header")
	}
	if err := vals.VerifyCommitLight(sh.ChainID, sh.Commit.BlockID, sh.Height, sh.Commit); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	if sh.Height == trustedHeight+1 {
		if !bytes.Equal(sh.ValidatorsHash, trustedNextValidatorsHash) {
			return errors.New("adjacent header's validators differ from the trusted next set")
		}
		return nil
	}
	if trustedNext == nil || !bytes.Equal(trustedNext.Hash(), trustedNextValidatorsHash) {
		return errors.New("trusted next validator set does not match the trusted state")
	}
	if err := trustedNext.VerifyCommitLightTrusting(sh.ChainID, sh.Commit, TrustLevel); err != nil {
		return fmt.Errorf("trust: %w", err)
	}
	return nil
}

// Build encodes a submission of sh against the trusted state at trustedHeight. trustedNext
// (the trusted header's next validator set) is used only when sh is not adjacent.
func Build(trustedHeight int64, sh *types.SignedHeader, vals, trustedNext *types.ValidatorSet) (contracts.HeaderSubmission, error) {
	h := sh.Header
	if h.Height <= 0 || h.Time.Unix() < 0 || sh.Commit.Round < 0 {
		return contracts.HeaderSubmission{}, errors.New("header height, time or round out of range")
	}
	if len(sh.Commit.Signatures) != vals.Size() {
		return contracts.HeaderSubmission{}, errors.New("commit and validator set differ in size")
	}
	leaves, err := OtherLeaves(h)
	if err != nil {
		return contracts.HeaderSubmission{}, err
	}
	sub := contracts.HeaderSubmission{
		Header: contracts.Header{
			ChainId:     []byte(h.ChainID),
			Height:      uint64(h.Height),
			TimeSeconds: uint64(h.Time.Unix()),
			TimeNanos:   uint32(h.Time.Nanosecond()), // #nosec G115 -- below 1e9
			OtherLeaves: leaves,
		},
		Commit: contracts.Commit{
			Round:      uint32(sh.Commit.Round),
			PartsTotal: sh.Commit.BlockID.PartSetHeader.Total,
		},
		Validators:        ABIValidators(vals),
		TrustedValidators: []contracts.Validator{},
		TrustedIndex:      []*big.Int{},
	}
	copy(sub.Header.ValidatorsHash[:], h.ValidatorsHash)
	copy(sub.Header.NextValidatorsHash[:], h.NextValidatorsHash)
	copy(sub.Header.AppHash[:], h.AppHash)
	copy(sub.Commit.BlockHash[:], sh.Commit.BlockID.Hash)
	copy(sub.Commit.PartsHash[:], sh.Commit.BlockID.PartSetHeader.Hash)
	for _, cs := range sh.Commit.Signatures {
		s := contracts.CommitSig{Flag: uint8(cs.BlockIDFlag), Signature: append([]byte{}, cs.Signature...)}
		if cs.BlockIDFlag != types.BlockIDFlagAbsent {
			if cs.Timestamp.Unix() < 0 {
				return contracts.HeaderSubmission{}, errors.New("vote time before 1970")
			}
			s.TimeSeconds = uint64(cs.Timestamp.Unix())
			s.TimeNanos = uint32(cs.Timestamp.Nanosecond()) // #nosec G115 -- below 1e9
		}
		sub.Commit.Signatures = append(sub.Commit.Signatures, s)
	}
	if h.Height != trustedHeight+1 {
		if trustedNext == nil {
			return contracts.HeaderSubmission{}, errors.New("a non-adjacent header needs the trusted next validator set")
		}
		sub.TrustedValidators = ABIValidators(trustedNext)
		for _, v := range vals.Validators {
			idx := contracts.NoTrustedIndex
			for j, tv := range trustedNext.Validators {
				if bytes.Equal(tv.PubKey.Bytes(), v.PubKey.Bytes()) {
					idx = big.NewInt(int64(j))
					break
				}
			}
			sub.TrustedIndex = append(sub.TrustedIndex, idx)
		}
	}
	return sub, nil
}

// OtherLeaves returns the RFC 6962 leaf hashes of the eight header fields the contract
// does not encode itself, after checking that all fourteen reproduce header.Hash().
func OtherLeaves(h *types.Header) ([8][32]byte, error) {
	var out [8][32]byte
	version, err := h.Version.Marshal()
	if err != nil {
		return out, fmt.Errorf("version: %w", err)
	}
	lbi := h.LastBlockID.ToProto()
	lastBlockID, err := lbi.Marshal()
	if err != nil {
		return out, fmt.Errorf("last block id: %w", err)
	}
	ts, err := gogotypes.StdTimeMarshal(h.Time)
	if err != nil {
		return out, fmt.Errorf("time: %w", err)
	}
	fields := [][]byte{
		version, cdcString(h.ChainID), cdcInt64(h.Height), ts, lastBlockID,
		cdcBytes(h.LastCommitHash), cdcBytes(h.DataHash), cdcBytes(h.ValidatorsHash),
		cdcBytes(h.NextValidatorsHash), cdcBytes(h.ConsensusHash), cdcBytes(h.AppHash),
		cdcBytes(h.LastResultsHash), cdcBytes(h.EvidenceHash), cdcBytes(h.ProposerAddress),
	}
	if !bytes.Equal(merkle.HashFromByteSlices(fields), h.Hash()) {
		return out, errors.New("header fields do not reproduce header.Hash()")
	}
	for i, idx := range []int{0, 4, 5, 6, 9, 11, 12, 13} {
		out[i] = sha256.Sum256(append([]byte{0}, fields[idx]...))
	}
	return out, nil
}

func cdcString(s string) []byte {
	if s == "" {
		return nil
	}
	b, _ := (&gogotypes.StringValue{Value: s}).Marshal() // cannot fail for a string
	return b
}

func cdcInt64(v int64) []byte {
	if v == 0 {
		return nil
	}
	b, _ := (&gogotypes.Int64Value{Value: v}).Marshal() // cannot fail for an int64
	return b
}

func cdcBytes(v []byte) []byte {
	if len(v) == 0 {
		return nil
	}
	b, _ := (&gogotypes.BytesValue{Value: v}).Marshal() // cannot fail for bytes
	return b
}

// ABIValidators converts a validator set to the contract's form, in canonical order.
func ABIValidators(vs *types.ValidatorSet) []contracts.Validator {
	out := make([]contracts.Validator, 0, vs.Size())
	for _, v := range vs.Validators {
		var a contracts.Validator
		copy(a.PubKey[:], v.PubKey.Bytes())
		a.Power = uint64(v.VotingPower) // #nosec G115 -- CometBFT powers are positive
		out = append(out, a)
	}
	return out
}
