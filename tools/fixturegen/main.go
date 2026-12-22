// Command fixturegen records real chain data, and generates synthetic CometBFT
// commits, as JSON test fixtures for the contracts. Every fixture carries a
// provenance block so a test can say exactly where its bytes came from.
//
// Subcommands:
//
//	comet     -rpc URL -height H -out FILE                  signed header, validator set, vote sign-bytes
//	wasmproof -rpc URL -contract ADDR -key HEX -out FILE    abci_query proof for a raw wasm storage key
//	beacon    -api URL -out FILE                            light-client finality update and bootstrap
//	synthetic -validators N -height H -out FILE             N-validator commit signed with seeded keys
//	vectors   -out DIR                                      message, commitment and payload test vectors
//	mpt-synthetic -out FILE                                 go-ethereum trie proofs incl. embedded nodes
//	ethproof  -rpc URL -address A -slot S -out FILE         eth_getProof for one storage slot
//	lc        -rpc URL -trusted H -height H2 -out FILE      light-client submission of a real header
//	lc-synthetic -out DIR                                   synthetic light-client submissions
//	ethlc     -beacon URL -rpc URL -address A -slot S -out FILE  Sepolia light-client updates and proofs
package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/btcsuite/btcd/btcutil/bech32"
	"github.com/cometbft/cometbft/crypto/ed25519"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmtversionpb "github.com/cometbft/cometbft/proto/tendermint/version"
	rpcclient "github.com/cometbft/cometbft/rpc/client"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	"github.com/cometbft/cometbft/types"
	cmtversion "github.com/cometbft/cometbft/version"
)

// Version is stamped into every fixture's provenance block.
const Version = "fixturegen/0.1.0"

const httpTimeout = 30 * time.Second

type provenance struct {
	Tool      string `json:"tool"`
	Source    string `json:"source"`
	ChainID   string `json:"chain_id,omitempty"`
	Height    int64  `json:"height,omitempty"`
	Synthetic bool   `json:"synthetic"`
	Generated string `json:"generated_at"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: fixturegen comet|wasmproof|beacon|synthetic|vectors|mpt-synthetic|ethproof|lc|lc-synthetic|ethlc [flags]")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var err error
	switch os.Args[1] {
	case "comet":
		err = cmdComet(ctx, os.Args[2:])
	case "wasmproof":
		err = cmdWasmProof(ctx, os.Args[2:])
	case "beacon":
		err = cmdBeacon(ctx, os.Args[2:])
	case "synthetic":
		err = cmdSynthetic(os.Args[2:])
	case "vectors":
		err = cmdVectors(os.Args[2:])
	case "mpt-synthetic":
		err = cmdMptSynthetic(os.Args[2:])
	case "ethproof":
		err = cmdEthProof(ctx, os.Args[2:])
	case "lc":
		err = cmdLightClient(ctx, os.Args[2:])
	case "lc-synthetic":
		err = cmdLightClientSynthetic(os.Args[2:])
	case "ethlc":
		err = cmdEthLightClient(ctx, os.Args[2:])
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		slog.Error("fixturegen failed", "cmd", os.Args[1], "err", err)
		os.Exit(1)
	}
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode fixture: %w", err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	slog.Info("fixture written", "path", path, "bytes", len(b))
	return nil
}

// ── CometBFT commit fixtures ───────────────────────────────────────────────

type voteFixture struct {
	Index     int    `json:"index"`
	Flag      int32  `json:"block_id_flag"`
	Validator string `json:"validator_address"`
	PubKey    string `json:"pub_key"`
	Power     int64  `json:"voting_power"`
	Timestamp string `json:"timestamp"`
	Signature string `json:"signature"`
	SignBytes string `json:"sign_bytes,omitempty"`
	// SignatureOK is null for absent votes, which carry no signature.
	SignatureOK *bool `json:"signature_valid"`
}

type cometFixture struct {
	Provenance    provenance      `json:"provenance"`
	SignedHeader  json.RawMessage `json:"signed_header"`
	HeaderHash    string          `json:"header_hash"`
	ValidatorHash string          `json:"validators_hash"`
	TotalPower    int64           `json:"total_voting_power"`
	Votes         []voteFixture   `json:"votes"`
}

// buildCometFixture checks the commit with CometBFT's own verifier before
// recording it, so a fixture is never silently wrong.
func buildCometFixture(p provenance, sh *types.SignedHeader, valSet *types.ValidatorSet) (*cometFixture, error) {
	if err := sh.ValidateBasic(sh.ChainID); err != nil {
		return nil, fmt.Errorf("signed header invalid: %w", err)
	}
	if err := valSet.VerifyCommitLight(sh.ChainID, sh.Commit.BlockID, sh.Height, sh.Commit); err != nil {
		return nil, fmt.Errorf("commit does not verify: %w", err)
	}
	raw, err := json.Marshal(sh)
	if err != nil {
		return nil, fmt.Errorf("encode signed header: %w", err)
	}
	f := &cometFixture{
		Provenance:    p,
		SignedHeader:  raw,
		HeaderHash:    hex.EncodeToString(sh.Header.Hash()),
		ValidatorHash: hex.EncodeToString(valSet.Hash()),
		TotalPower:    valSet.TotalVotingPower(),
	}
	for i, cs := range sh.Commit.Signatures {
		v := voteFixture{Index: i, Flag: int32(cs.BlockIDFlag), Signature: hex.EncodeToString(cs.Signature)}
		if cs.BlockIDFlag != types.BlockIDFlagAbsent {
			_, val := valSet.GetByAddress(cs.ValidatorAddress)
			if val == nil {
				return nil, fmt.Errorf("vote %d: validator %X not in set", i, cs.ValidatorAddress)
			}
			msg := sh.Commit.VoteSignBytes(sh.ChainID, int32(i))
			v.Validator = hex.EncodeToString(cs.ValidatorAddress)
			v.PubKey = hex.EncodeToString(val.PubKey.Bytes())
			v.Power = val.VotingPower
			v.Timestamp = cs.Timestamp.UTC().Format(time.RFC3339Nano)
			v.SignBytes = hex.EncodeToString(msg)
			ok := val.PubKey.VerifySignature(msg, cs.Signature)
			v.SignatureOK = &ok
		}
		f.Votes = append(f.Votes, v)
	}
	return f, nil
}

func cmdComet(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("comet", flag.ContinueOnError)
	rpc := fs.String("rpc", "", "CometBFT RPC URL")
	height := fs.Int64("height", 0, "block height (0 = latest committed)")
	out := fs.String("out", "", "output file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rpc == "" || *out == "" {
		return errors.New("-rpc and -out are required")
	}
	c, err := rpchttp.New(*rpc, "/websocket")
	if err != nil {
		return fmt.Errorf("rpc client: %w", err)
	}
	var hp *int64
	if *height > 0 {
		hp = height
	}
	com, err := c.Commit(ctx, hp)
	if err != nil {
		return fmt.Errorf("fetch commit: %w", err)
	}
	h := com.SignedHeader.Height
	valSet, err := fetchValidators(ctx, c, h)
	if err != nil {
		return err
	}
	p := provenance{Tool: Version, Source: *rpc, ChainID: com.SignedHeader.ChainID, Height: h, Generated: now()}
	f, err := buildCometFixture(p, &com.SignedHeader, valSet)
	if err != nil {
		return err
	}
	return writeJSON(*out, f)
}

// fetchValidators pages through the full validator set at a height.
func fetchValidators(ctx context.Context, c *rpchttp.HTTP, h int64) (*types.ValidatorSet, error) {
	var vals []*types.Validator
	perPage := 100
	for page := 1; ; page++ {
		pg := page
		r, err := c.Validators(ctx, &h, &pg, &perPage)
		if err != nil {
			return nil, fmt.Errorf("fetch validators page %d: %w", page, err)
		}
		vals = append(vals, r.Validators...)
		if len(vals) >= r.Total || len(r.Validators) == 0 {
			break
		}
	}
	return types.NewValidatorSet(vals), nil
}

// ── Wasm storage proofs ────────────────────────────────────────────────────

func cmdWasmProof(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("wasmproof", flag.ContinueOnError)
	rpc := fs.String("rpc", "", "CometBFT RPC URL")
	contract := fs.String("contract", "", "contract address (bech32)")
	key := fs.String("key", "", "contract storage key, hex")
	out := fs.String("out", "", "output file")
	extra := fs.String("extra", "", "optional JSON object merged into the fixture as \"extra\"")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rpc == "" || *contract == "" || *key == "" || *out == "" {
		return errors.New("-rpc, -contract, -key and -out are required")
	}
	addr, err := decodeBech32(*contract)
	if err != nil {
		return err
	}
	k, err := hex.DecodeString(*key)
	if err != nil {
		return fmt.Errorf("key hex: %w", err)
	}
	// Spike S1: the IAVL key is 0x03 || contract address (32 bytes, no length prefix) || key.
	iavlKey := append(append([]byte{0x03}, addr...), k...)
	c, err := rpchttp.New(*rpc, "/websocket")
	if err != nil {
		return fmt.Errorf("rpc client: %w", err)
	}
	// Query one block behind the tip: the proof is checked against the app
	// hash in header H+1, which must already exist.
	st, err := c.Status(ctx)
	if err != nil {
		return fmt.Errorf("status: %w", err)
	}
	if st.SyncInfo.LatestBlockHeight < 2 {
		return errors.New("chain too young for a proof")
	}
	opts := rpcQueryOpts()
	opts.Height = st.SyncInfo.LatestBlockHeight - 1
	res, err := c.ABCIQueryWithOptions(ctx, "/store/wasm/key", iavlKey, opts)
	if err != nil {
		return fmt.Errorf("abci_query: %w", err)
	}
	r := res.Response
	if r.Value == nil {
		return fmt.Errorf("key not present at height %d", r.Height)
	}
	if r.ProofOps == nil || len(r.ProofOps.Ops) != 2 {
		return errors.New("expected 2 proof ops (iavl, simple)")
	}
	// The proof is against the app hash committed in the next block's header.
	next := r.Height + 1
	hdr, err := c.Header(ctx, &next)
	if err != nil {
		return fmt.Errorf("fetch header %d: %w", next, err)
	}
	flat, err := flattenWasmProof(r.ProofOps.Ops, iavlKey, r.Value, hdr.Header.AppHash)
	if err != nil {
		return err
	}
	ops := make([]map[string]string, 0, 2)
	for _, op := range r.ProofOps.Ops {
		ops = append(ops, map[string]string{"type": op.Type, "key": hex.EncodeToString(op.Key), "data": hex.EncodeToString(op.Data)})
	}
	fixture := map[string]any{
		"provenance":       provenance{Tool: Version, Source: *rpc, ChainID: hdr.Header.ChainID, Height: r.Height, Generated: now()},
		"iavl_key":         hx(iavlKey),
		"value":            hx(r.Value),
		"query_height":     r.Height,
		"app_hash_height":  next,
		"app_hash":         hx(hdr.Header.AppHash),
		"proof_ops":        ops,
		"contract_address": hx(addr),
		"proof":            flat,
	}
	if *extra != "" {
		var e map[string]any
		if err := json.Unmarshal([]byte(*extra), &e); err != nil {
			return fmt.Errorf("-extra: %w", err)
		}
		fixture["extra"] = e
	}
	return writeJSON(*out, fixture)
}

// ── Beacon light-client data ───────────────────────────────────────────────

func cmdBeacon(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("beacon", flag.ContinueOnError)
	api := fs.String("api", "", "beacon API URL")
	out := fs.String("out", "", "output file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *api == "" || *out == "" {
		return errors.New("-api and -out are required")
	}
	update, err := getJSON(ctx, *api+"/eth/v1/beacon/light_client/finality_update")
	if err != nil {
		return err
	}
	var u struct {
		Data struct {
			Finalized struct {
				Beacon beaconHeader `json:"beacon"`
			} `json:"finalized_header"`
		} `json:"data"`
	}
	if err := json.Unmarshal(update, &u); err != nil {
		return fmt.Errorf("decode finality update: %w", err)
	}
	root, err := u.Data.Finalized.Beacon.hashTreeRoot()
	if err != nil {
		return err
	}
	bootstrap, err := getJSON(ctx, *api+"/eth/v1/beacon/light_client/bootstrap/0x"+hex.EncodeToString(root))
	if err != nil {
		return err
	}
	genesis, err := getJSON(ctx, *api+"/eth/v1/beacon/genesis")
	if err != nil {
		return err
	}
	return writeJSON(*out, map[string]any{
		"provenance":      provenance{Tool: Version, Source: *api, Generated: now()},
		"genesis":         json.RawMessage(genesis),
		"finality_update": json.RawMessage(update),
		"bootstrap":       json.RawMessage(bootstrap),
	})
}

type beaconHeader struct {
	Slot          string `json:"slot"`
	ProposerIndex string `json:"proposer_index"`
	ParentRoot    string `json:"parent_root"`
	StateRoot     string `json:"state_root"`
	BodyRoot      string `json:"body_root"`
}

// hashTreeRoot is SSZ hash_tree_root(BeaconBlockHeader): five fields padded to eight leaves.
func (h beaconHeader) hashTreeRoot() ([]byte, error) {
	leaves := make([][]byte, 8)
	for i := range leaves {
		leaves[i] = make([]byte, 32)
	}
	for i, n := range []string{h.Slot, h.ProposerIndex} {
		var v uint64
		if _, err := fmt.Sscan(n, &v); err != nil {
			return nil, fmt.Errorf("header field %d: %w", i, err)
		}
		binary.LittleEndian.PutUint64(leaves[i], v)
	}
	for i, r := range []string{h.ParentRoot, h.StateRoot, h.BodyRoot} {
		b, err := hex.DecodeString(trim0x(r))
		if err != nil || len(b) != 32 {
			return nil, fmt.Errorf("header root %d invalid", i)
		}
		leaves[2+i] = b
	}
	for len(leaves) > 1 {
		next := make([][]byte, 0, len(leaves)/2)
		for i := 0; i < len(leaves); i += 2 {
			s := sha256.Sum256(append(append([]byte{}, leaves[i]...), leaves[i+1]...))
			next = append(next, s[:])
		}
		leaves = next
	}
	return leaves[0], nil
}

func getJSON(ctx context.Context, u string) ([]byte, error) {
	if _, err := url.ParseRequestURI(u); err != nil {
		return nil, fmt.Errorf("bad url: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: httpTimeout}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", u, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", u, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: status %d", u, resp.StatusCode)
	}
	return body, nil
}

// ── Synthetic commits ──────────────────────────────────────────────────────

func cmdSynthetic(args []string) error {
	fs := flag.NewFlagSet("synthetic", flag.ContinueOnError)
	n := fs.Int("validators", 4, "number of validators")
	height := fs.Int64("height", 100, "block height")
	chainID := fs.String("chain-id", "tessera-synthetic-1", "chain id")
	out := fs.String("out", "", "output file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" || *n < 1 || *height < 1 {
		return errors.New("-out is required; -validators and -height must be positive")
	}
	sh, valSet, err := syntheticCommit(*chainID, *height, *n)
	if err != nil {
		return err
	}
	p := provenance{Tool: Version, Source: "synthetic", ChainID: *chainID, Height: *height, Synthetic: true, Generated: now()}
	f, err := buildCometFixture(p, sh, valSet)
	if err != nil {
		return err
	}
	return writeJSON(*out, f)
}

// syntheticCommit builds a commit signed by n validators whose keys derive from
// fixed seeds, using CometBFT's own types so every encoding is authoritative.
// Timestamps are fixed, so the output is byte-for-byte reproducible.
func syntheticCommit(chainID string, height int64, n int) (*types.SignedHeader, *types.ValidatorSet, error) {
	keys := make(map[string]ed25519.PrivKey, n)
	vals := make([]*types.Validator, 0, n)
	for i := 0; i < n; i++ {
		seed := sha256.Sum256([]byte(fmt.Sprintf("tessera-synthetic-validator-%d", i)))
		pk := ed25519.GenPrivKeyFromSecret(seed[:])
		keys[string(pk.PubKey().Address())] = pk
		vals = append(vals, types.NewValidator(pk.PubKey(), int64(10+i)))
	}
	valSet := types.NewValidatorSet(vals)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	header := types.Header{
		Version:            cmtversionpb.Consensus{Block: cmtversion.BlockProtocol, App: 0},
		ChainID:            chainID,
		Height:             height,
		Time:               base,
		LastBlockID:        types.BlockID{Hash: seeded("last-block"), PartSetHeader: types.PartSetHeader{Total: 1, Hash: seeded("last-parts")}},
		LastCommitHash:     seeded("last-commit"),
		DataHash:           seeded("data"),
		ValidatorsHash:     valSet.Hash(),
		NextValidatorsHash: valSet.Hash(),
		ConsensusHash:      seeded("consensus"),
		AppHash:            seeded("app"),
		LastResultsHash:    seeded("results"),
		EvidenceHash:       seeded("evidence"),
		ProposerAddress:    valSet.GetProposer().Address,
	}
	blockID := types.BlockID{Hash: header.Hash(), PartSetHeader: types.PartSetHeader{Total: 1, Hash: seeded("parts")}}
	sigs := make([]types.CommitSig, valSet.Size())
	for i, v := range valSet.Validators {
		vote := &types.Vote{
			Type:             cmtproto.PrecommitType,
			Height:           height,
			Round:            0,
			BlockID:          blockID,
			Timestamp:        base.Add(time.Duration(i+1) * time.Millisecond),
			ValidatorAddress: v.Address,
			ValidatorIndex:   int32(i),
		}
		sig, err := keys[string(v.Address)].Sign(types.VoteSignBytes(chainID, vote.ToProto()))
		if err != nil {
			return nil, nil, fmt.Errorf("sign vote %d: %w", i, err)
		}
		sigs[i] = types.CommitSig{BlockIDFlag: types.BlockIDFlagCommit, ValidatorAddress: v.Address, Timestamp: vote.Timestamp, Signature: sig}
	}
	commit := &types.Commit{Height: height, Round: 0, BlockID: blockID, Signatures: sigs}
	return &types.SignedHeader{Header: &header, Commit: commit}, valSet, nil
}

func seeded(label string) []byte {
	s := sha256.Sum256([]byte("tessera-synthetic-" + label))
	return s[:]
}

// ── helpers ────────────────────────────────────────────────────────────────

func trim0x(s string) string {
	if len(s) >= 2 && s[0:2] == "0x" {
		return s[2:]
	}
	return s
}

func rpcQueryOpts() rpcclient.ABCIQueryOptions { return rpcclient.ABCIQueryOptions{Prove: true} }

// decodeBech32 returns the raw address bytes of a bech32 account or contract address.
func decodeBech32(addr string) ([]byte, error) {
	_, data, err := bech32.DecodeNoLimit(addr)
	if err != nil {
		return nil, fmt.Errorf("bech32 decode %q: %w", addr, err)
	}
	b, err := bech32.ConvertBits(data, 5, 8, false)
	if err != nil {
		return nil, fmt.Errorf("bech32 convert %q: %w", addr, err)
	}
	return b, nil
}
