package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"time"

	"github.com/cometbft/cometbft/crypto/ed25519"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmtversionpb "github.com/cometbft/cometbft/proto/tendermint/version"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	"github.com/cometbft/cometbft/types"
	cmtversion "github.com/cometbft/cometbft/version"
	"github.com/oasisprotocol/curve25519-voi/curve"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/tendermint"
)

// Light-client fixtures: a trusted consensus state plus a HeaderSubmission, ABI-encoded exactly
// as TendermintLightClient.submitHeader takes it (SPEC §6.2). The encoder here is the reference
// the relayer's encoder is tested against.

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
	sub, err := tendermint.Build(trusted.Height, sh, vals, trustedNext)
	if err != nil {
		return nil, err
	}
	f := &lcFixture{
		Provenance: p, Scenario: scenario, ChainID: h.ChainID,
		TrustedHeight: trusted.Height, Trusted: stateOf(trusted),
		Height: h.Height, TimeNs: uint64(h.Time.UnixNano()),
		HeaderHash: hex0x(h.Hash()), AppHash: hex0x(h.AppHash), Validators: vals.Size(),
	}
	for i, cs := range sh.Commit.Signatures {
		v := lcVote{Index: i, Flag: int(cs.BlockIDFlag), SignBytes: "0x"}
		if cs.BlockIDFlag == types.BlockIDFlagCommit {
			msg := sh.Commit.VoteSignBytes(h.ChainID, int32(i))
			v.SignBytes = hex0x(msg)
			v.Valid = vals.Validators[i].PubKey.VerifySignature(msg, cs.Signature)
		}
		f.Votes = append(f.Votes, v)
	}
	enc, err := contracts.MustABI(contracts.TendermintLightClient).Methods["submitHeader"].Inputs[1:].Pack(sub)
	if err != nil {
		return nil, fmt.Errorf("abi-encode submission: %w", err)
	}
	f.Submission = hex0x(enc)
	return f, nil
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
		if err := trustedNext.VerifyCommitLightTrusting(sh.ChainID, sh.Commit, tendermint.TrustLevel); err != nil {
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
		// 31 and 32 bracket the validator count at which checking every signature in one
		// transaction passes the 2^24 per-transaction gas cap (BENCHMARKS.md).
		{name: "adjacent-31", n: 31, skip: 1, forged: -1, torsion: -1},
		{name: "adjacent-32", n: 32, skip: 1, forged: -1, torsion: -1},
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
			if err := trustedSet.VerifyCommitLightTrusting(chainID, sh.Commit, tendermint.TrustLevel); err != nil {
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

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
