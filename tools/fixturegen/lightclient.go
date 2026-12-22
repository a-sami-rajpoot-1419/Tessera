package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"path/filepath"
	"time"

	"github.com/cometbft/cometbft/crypto/ed25519"
	"github.com/cometbft/cometbft/crypto/merkle"
	cmtmath "github.com/cometbft/cometbft/libs/math"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmtversionpb "github.com/cometbft/cometbft/proto/tendermint/version"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	"github.com/cometbft/cometbft/types"
	cmtversion "github.com/cometbft/cometbft/version"
	gogotypes "github.com/cosmos/gogoproto/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/oasisprotocol/curve25519-voi/curve"
)

// Light-client fixtures: a trusted consensus state plus a HeaderSubmission, ABI-encoded exactly
// as TendermintLightClient.submitHeader takes it (SPEC §6.2). The encoder here is the reference
// the relayer's encoder is tested against.

type abiValidator struct {
	PubKey [32]byte
	Power  uint64
}

type abiHeader struct {
	ChainId            []byte //nolint:revive // must match the Solidity field name chainId
	Height             uint64
	TimeSeconds        uint64
	TimeNanos          uint32
	ValidatorsHash     [32]byte
	NextValidatorsHash [32]byte
	AppHash            [32]byte
	OtherLeaves        [8][32]byte
}

type abiCommitSig struct {
	Flag        uint8
	TimeSeconds uint64
	TimeNanos   uint32
	Signature   []byte
}

type abiCommit struct {
	Round      uint32
	BlockHash  [32]byte
	PartsTotal uint32
	PartsHash  [32]byte
	Signatures []abiCommitSig
}

type abiSubmission struct {
	Header            abiHeader
	Commit            abiCommit
	Validators        []abiValidator
	TrustedValidators []abiValidator
	TrustedIndex      []*big.Int
}

var submissionArgs = func() abi.Arguments {
	validator := []abi.ArgumentMarshaling{{Name: "pubKey", Type: "bytes32"}, {Name: "power", Type: "uint64"}}
	t, err := abi.NewType("tuple", "HeaderSubmission", []abi.ArgumentMarshaling{
		{Name: "header", Type: "tuple", Components: []abi.ArgumentMarshaling{
			{Name: "chainId", Type: "bytes"},
			{Name: "height", Type: "uint64"},
			{Name: "timeSeconds", Type: "uint64"},
			{Name: "timeNanos", Type: "uint32"},
			{Name: "validatorsHash", Type: "bytes32"},
			{Name: "nextValidatorsHash", Type: "bytes32"},
			{Name: "appHash", Type: "bytes32"},
			{Name: "otherLeaves", Type: "bytes32[8]"},
		}},
		{Name: "commit", Type: "tuple", Components: []abi.ArgumentMarshaling{
			{Name: "round", Type: "uint32"},
			{Name: "blockHash", Type: "bytes32"},
			{Name: "partsTotal", Type: "uint32"},
			{Name: "partsHash", Type: "bytes32"},
			{Name: "signatures", Type: "tuple[]", Components: []abi.ArgumentMarshaling{
				{Name: "flag", Type: "uint8"},
				{Name: "timeSeconds", Type: "uint64"},
				{Name: "timeNanos", Type: "uint32"},
				{Name: "signature", Type: "bytes"},
			}},
		}},
		{Name: "validators", Type: "tuple[]", Components: validator},
		{Name: "trustedValidators", Type: "tuple[]", Components: validator},
		{Name: "trustedIndex", Type: "uint256[]"},
	})
	if err != nil {
		panic(err)
	}
	return abi.Arguments{{Type: t}}
}()

type lcState struct {
	AppHash            string `json:"app_hash"`
	ValidatorsHash     string `json:"validators_hash"`
	NextValidatorsHash string `json:"next_validators_hash"`
	TimestampNs        uint64 `json:"timestamp_ns,string"`
}

type lcVote struct {
	Index     int    `json:"index"`
	Flag      int    `json:"flag"`
	Valid     bool   `json:"valid"`
	SignBytes string `json:"sign_bytes"`
}

type lcFixture struct {
	Provenance    provenance `json:"provenance"`
	Scenario      string     `json:"scenario"`
	ChainID       string     `json:"chain_id"`
	TrustedHeight int64      `json:"trusted_height"`
	Trusted       lcState    `json:"trusted"`
	Height        int64      `json:"height"`
	TimeNs        uint64     `json:"time_ns,string"`
	HeaderHash    string     `json:"header_hash"`
	AppHash       string     `json:"app_hash"`
	Validators    int        `json:"validators"`
	Submission    string     `json:"submission"`
	Votes         []lcVote   `json:"votes"`
}

// buildLCFixture encodes a submission of sh against a trusted header. trustedNext is the
// trusted header's next validator set, used when the new header is not adjacent.
func buildLCFixture(p provenance, scenario string, trusted *types.Header, sh *types.SignedHeader,
	vals, trustedNext *types.ValidatorSet,
) (*lcFixture, error) {
	h := sh.Header
	leaves, err := otherLeaves(h)
	if err != nil {
		return nil, err
	}
	sub := abiSubmission{
		Header: abiHeader{
			ChainId:     []byte(h.ChainID),
			Height:      uint64(h.Height),
			TimeSeconds: uint64(h.Time.Unix()),
			TimeNanos:   uint32(h.Time.Nanosecond()),
			OtherLeaves: leaves,
		},
		Commit: abiCommit{
			Round:      uint32(sh.Commit.Round),
			PartsTotal: sh.Commit.BlockID.PartSetHeader.Total,
		},
		TrustedValidators: []abiValidator{},
		TrustedIndex:      []*big.Int{},
	}
	copy(sub.Header.ValidatorsHash[:], h.ValidatorsHash)
	copy(sub.Header.NextValidatorsHash[:], h.NextValidatorsHash)
	copy(sub.Header.AppHash[:], h.AppHash)
	copy(sub.Commit.BlockHash[:], sh.Commit.BlockID.Hash)
	copy(sub.Commit.PartsHash[:], sh.Commit.BlockID.PartSetHeader.Hash)
	sub.Validators = toABIValidators(vals)

	f := &lcFixture{
		Provenance: p, Scenario: scenario, ChainID: h.ChainID,
		TrustedHeight: trusted.Height, Trusted: stateOf(trusted),
		Height: h.Height, TimeNs: uint64(h.Time.UnixNano()),
		HeaderHash: hex0x(h.Hash()), AppHash: hex0x(h.AppHash), Validators: vals.Size(),
	}
	for i, cs := range sh.Commit.Signatures {
		s := abiCommitSig{Flag: uint8(cs.BlockIDFlag), Signature: append([]byte{}, cs.Signature...)}
		v := lcVote{Index: i, Flag: int(cs.BlockIDFlag), SignBytes: "0x"}
		if cs.BlockIDFlag != types.BlockIDFlagAbsent {
			s.TimeSeconds = uint64(cs.Timestamp.Unix())
			s.TimeNanos = uint32(cs.Timestamp.Nanosecond())
		}
		if cs.BlockIDFlag == types.BlockIDFlagCommit {
			msg := sh.Commit.VoteSignBytes(h.ChainID, int32(i))
			v.SignBytes = hex0x(msg)
			v.Valid = vals.Validators[i].PubKey.VerifySignature(msg, cs.Signature)
		}
		sub.Commit.Signatures = append(sub.Commit.Signatures, s)
		f.Votes = append(f.Votes, v)
	}
	if h.Height != trusted.Height+1 {
		sub.TrustedValidators = toABIValidators(trustedNext)
		for _, v := range vals.Validators {
			idx := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
			for j, tv := range trustedNext.Validators {
				if bytes.Equal(tv.PubKey.Bytes(), v.PubKey.Bytes()) {
					idx = big.NewInt(int64(j))
					break
				}
			}
			sub.TrustedIndex = append(sub.TrustedIndex, idx)
		}
	}
	enc, err := submissionArgs.Pack(sub)
	if err != nil {
		return nil, fmt.Errorf("abi-encode submission: %w", err)
	}
	f.Submission = hex0x(enc)
	return f, nil
}

// otherLeaves returns the RFC 6962 leaf hashes of the eight header fields the contract does not
// encode itself, after checking that all fourteen reproduce header.Hash().
func otherLeaves(h *types.Header) ([8][32]byte, error) {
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
	b, _ := (&gogotypes.StringValue{Value: s}).Marshal()
	return b
}

func cdcInt64(v int64) []byte {
	if v == 0 {
		return nil
	}
	b, _ := (&gogotypes.Int64Value{Value: v}).Marshal()
	return b
}

func cdcBytes(v []byte) []byte {
	if len(v) == 0 {
		return nil
	}
	b, _ := (&gogotypes.BytesValue{Value: v}).Marshal()
	return b
}

func toABIValidators(vs *types.ValidatorSet) []abiValidator {
	out := make([]abiValidator, 0, vs.Size())
	for _, v := range vs.Validators {
		var a abiValidator
		copy(a.PubKey[:], v.PubKey.Bytes())
		a.Power = uint64(v.VotingPower)
		out = append(out, a)
	}
	return out
}

func stateOf(h *types.Header) lcState {
	return lcState{
		AppHash: hex0x(h.AppHash), ValidatorsHash: hex0x(h.ValidatorsHash),
		NextValidatorsHash: hex0x(h.NextValidatorsHash), TimestampNs: uint64(h.Time.UnixNano()),
	}
}

// ── devnet ─────────────────────────────────────────────────────────────────

func cmdLightClient(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("lc", flag.ContinueOnError)
	rpc := fs.String("rpc", "", "CometBFT RPC URL")
	trustedH := fs.Int64("trusted", 0, "trusted height")
	height := fs.Int64("height", 0, "height to submit")
	out := fs.String("out", "", "output file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rpc == "" || *out == "" || *trustedH <= 0 || *height <= *trustedH {
		return errors.New("-rpc, -out, -trusted and -height > trusted are required")
	}
	c, err := rpchttp.New(*rpc, "/websocket")
	if err != nil {
		return fmt.Errorf("rpc client: %w", err)
	}
	tc, err := c.Commit(ctx, trustedH)
	if err != nil {
		return fmt.Errorf("fetch trusted header: %w", err)
	}
	com, err := c.Commit(ctx, height)
	if err != nil {
		return fmt.Errorf("fetch header: %w", err)
	}
	vals, err := fetchValidators(ctx, c, *height)
	if err != nil {
		return err
	}
	trustedNextHeight := *trustedH + 1
	trustedNext, err := fetchValidators(ctx, c, trustedNextHeight)
	if err != nil {
		return err
	}
	sh := &com.SignedHeader
	if err := vals.VerifyCommitLight(sh.ChainID, sh.Commit.BlockID, sh.Height, sh.Commit); err != nil {
		return fmt.Errorf("commit does not verify: %w", err)
	}
	if !bytes.Equal(trustedNext.Hash(), tc.SignedHeader.NextValidatorsHash) {
		return errors.New("trusted next validator set does not match the trusted header")
	}
	scenario := "devnet-adjacent"
	if *height != *trustedH+1 {
		scenario = "devnet-skipping"
		if err := trustedNext.VerifyCommitLightTrusting(sh.ChainID, sh.Commit, defaultTrustLevel()); err != nil {
			return fmt.Errorf("trusting verification: %w", err)
		}
	}
	p := provenance{Tool: Version, Source: *rpc, ChainID: sh.ChainID, Height: *height, Generated: now()}
	f, err := buildLCFixture(p, scenario, tc.SignedHeader.Header, sh, vals, trustedNext)
	if err != nil {
		return err
	}
	return writeJSON(*out, f)
}

// ── synthetic ──────────────────────────────────────────────────────────────

type synthSpec struct {
	name     string
	n        int   // validators in the new header's set
	keep     int   // when >0, the new set keeps the first `keep` trusted keys and adds new ones
	skip     int64 // height gap from the trusted header (1 = adjacent)
	round    int32
	absent   []int // validator indexes (sorted set order) that did not vote
	nilVotes []int
	forged   int // index whose signature is corrupted, or -1
	torsion  int // index signed with R plus an order-8 point (valid only under ZIP-215), or -1
}

func cmdLightClientSynthetic(args []string) error {
	fs := flag.NewFlagSet("lc-synthetic", flag.ContinueOnError)
	out := fs.String("out", "", "output directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("-out is required")
	}
	specs := []synthSpec{
		{name: "adjacent-4", n: 4, skip: 1, forged: -1, torsion: -1},
		{name: "adjacent-10", n: 10, skip: 1, forged: -1, torsion: -1},
		{name: "adjacent-25", n: 25, skip: 1, forged: -1, torsion: -1},
		{name: "adjacent-50", n: 50, skip: 1, forged: -1, torsion: -1},
		{name: "adjacent-100", n: 100, skip: 1, forged: -1, torsion: -1},
		{name: "adjacent-150", n: 150, skip: 1, forged: -1, torsion: -1},
		{name: "skipping-valset-change", n: 10, keep: 6, skip: 20, forged: -1, torsion: -1},
		{name: "absent-nil-round1", n: 7, skip: 1, round: 1, absent: []int{6}, nilVotes: []int{5}, forged: -1, torsion: -1},
		{name: "forged-signature", n: 4, skip: 1, forged: 2, torsion: -1},
		{name: "zip215-only-signature", n: 4, skip: 1, forged: -1, torsion: 1},
	}
	for _, s := range specs {
		f, err := synthFixture(s)
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		if err := writeJSON(filepath.Join(*out, "synthetic-"+s.name+".json"), f); err != nil {
			return err
		}
	}
	return nil
}

func synthKey(label string, i int) ed25519.PrivKey {
	seed := sha256.Sum256([]byte(fmt.Sprintf("tessera-lc-%s-%d", label, i)))
	return ed25519.GenPrivKeyFromSecret(seed[:])
}

func synthFixture(s synthSpec) (*lcFixture, error) {
	const chainID = "tessera-synthetic-1"
	const trustedHeight = int64(100)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	keys := map[string]ed25519.PrivKey{}
	mkSet := func(labels []string, idx []int) *types.ValidatorSet {
		vs := make([]*types.Validator, 0, len(idx))
		for k, i := range idx {
			pk := synthKey(labels[k], i)
			keys[string(pk.PubKey().Address())] = pk
			vs = append(vs, types.NewValidator(pk.PubKey(), int64(10+i)))
		}
		return types.NewValidatorSet(vs)
	}
	trustedLabels, trustedIdx := make([]string, s.n), make([]int, s.n)
	for i := range trustedIdx {
		trustedLabels[i], trustedIdx[i] = "a", i
	}
	trustedSet := mkSet(trustedLabels, trustedIdx)
	newSet := trustedSet
	if s.keep > 0 {
		labels, idx := make([]string, s.n), make([]int, s.n)
		for i := 0; i < s.n; i++ {
			labels[i], idx[i] = "a", i
			if i >= s.keep {
				labels[i] = "b"
			}
		}
		newSet = mkSet(labels, idx)
	}

	trusted := synthHeader(chainID, trustedHeight, base, trustedSet, trustedSet)
	height := trustedHeight + s.skip
	header := synthHeader(chainID, height, base.Add(time.Duration(s.skip)*5*time.Second+123456789), newSet, newSet)
	blockID := types.BlockID{Hash: header.Hash(), PartSetHeader: types.PartSetHeader{Total: 3, Hash: seeded("parts-" + s.name)}}

	torsion, err := decompress(mustHex("c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a"))
	if err != nil {
		return nil, err
	}
	sigs := make([]types.CommitSig, newSet.Size())
	for i, v := range newSet.Validators {
		if contains(s.absent, i) {
			sigs[i] = types.NewCommitSigAbsent()
			continue
		}
		vote := &types.Vote{
			Type: cmtproto.PrecommitType, Height: height, Round: s.round, BlockID: blockID,
			Timestamp:        header.Time.Add(time.Duration(i+1) * time.Millisecond),
			ValidatorAddress: v.Address, ValidatorIndex: int32(i),
		}
		flagv := types.BlockIDFlagCommit
		if contains(s.nilVotes, i) {
			vote.BlockID = types.BlockID{}
			flagv = types.BlockIDFlagNil
		}
		if i == 0 {
			vote.Timestamp = header.Time.Truncate(time.Second).Add(time.Second) // a vote with nanos = 0
		}
		priv := keys[string(v.Address)]
		msg := types.VoteSignBytes(chainID, vote.ToProto())
		var sig []byte
		if i == s.torsion {
			a, prefix := expandSeed(priv[:32])
			r := wideScalar(sha512Sum(prefix, msg))
			var rP, rT curve.EdwardsPoint
			rP.Mul(curve.ED25519_BASEPOINT_POINT, r)
			rT.Add(&rP, torsion)
			sig = signWith(r, a, compress(&rT), priv.PubKey().Bytes(), msg)
			if !priv.PubKey().VerifySignature(msg, sig) || cofactorless(priv.PubKey().Bytes(), sig, msg) {
				return nil, errors.New("torsion signature is not ZIP-215-only")
			}
		} else if sig, err = priv.Sign(msg); err != nil {
			return nil, fmt.Errorf("sign: %w", err)
		}
		if i == s.forged {
			sig[40] ^= 0x01 // in S, so a challenge runs the full verification
		}
		sigs[i] = types.CommitSig{BlockIDFlag: flagv, ValidatorAddress: v.Address, Timestamp: vote.Timestamp, Signature: sig}
	}
	sh := &types.SignedHeader{Header: header, Commit: &types.Commit{Height: height, Round: s.round, BlockID: blockID, Signatures: sigs}}
	if s.forged < 0 {
		if err := newSet.VerifyCommitLight(chainID, blockID, height, sh.Commit); err != nil {
			return nil, fmt.Errorf("commit does not verify: %w", err)
		}
		if s.skip > 1 {
			if err := trustedSet.VerifyCommitLightTrusting(chainID, sh.Commit, defaultTrustLevel()); err != nil {
				return nil, fmt.Errorf("trusting verification: %w", err)
			}
		}
	}
	p := provenance{Tool: Version, Source: "synthetic", ChainID: chainID, Height: height, Synthetic: true}
	return buildLCFixture(p, s.name, trusted, sh, newSet, trustedSet)
}

func synthHeader(chainID string, height int64, t time.Time, vals, next *types.ValidatorSet) *types.Header {
	h := fmt.Sprintf("%d", height)
	return &types.Header{
		Version:            cmtversionpb.Consensus{Block: cmtversion.BlockProtocol, App: 0},
		ChainID:            chainID,
		Height:             height,
		Time:               t,
		LastBlockID:        types.BlockID{Hash: seeded("last-block-" + h), PartSetHeader: types.PartSetHeader{Total: 1, Hash: seeded("last-parts-" + h)}},
		LastCommitHash:     seeded("last-commit-" + h),
		DataHash:           seeded("data-" + h),
		ValidatorsHash:     vals.Hash(),
		NextValidatorsHash: next.Hash(),
		ConsensusHash:      seeded("consensus"),
		AppHash:            seeded("app-" + h),
		LastResultsHash:    seeded("results-" + h),
		EvidenceHash:       seeded("evidence-" + h),
		ProposerAddress:    vals.GetProposer().Address,
	}
}

func defaultTrustLevel() cmtmath.Fraction { return cmtmath.Fraction{Numerator: 1, Denominator: 3} }

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
