package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"regexp"

	"github.com/tessera-bridge/tessera/internal/deployments"
)

// config is a deployment's committed parameters (deployments/config/<network>.json).
// Nothing in it is secret: keys and endpoints come from the environment.
type config struct {
	Network        string                  `json:"network"`
	SepoliaChainID uint64                  `json:"sepolia_chain_id"`
	CosmosChainID  string                  `json:"cosmos_chain_id"`
	Chain          deployments.CosmosChain `json:"chain"`
	// DenomCreationFee is what the chain's token factory charges a contract that creates a
	// denom, in fee_denom base units. The deployer sends it to the bridge-mint.
	DenomCreationFee amount      `json:"denom_creation_fee"`
	LightClient      lightClient `json:"tendermint_light_client"`
	RateLimit        amount      `json:"rate_limit"` // of each bridge app, base units per hour
	// The deployment refuses to start below these balances, so it cannot run dry half way.
	MinDeployerWei  amount `json:"min_deployer_wei"`
	MinDeployerFees amount `json:"min_deployer_fees"` // fee_denom base units
}

type lightClient struct {
	TrustingPeriod  uint64 `json:"trusting_period_seconds"`
	MaxClockDrift   uint64 `json:"max_clock_drift_seconds"`
	ChallengeWindow uint64 `json:"challenge_window_seconds"`
	MinBond         amount `json:"min_bond_wei"`
}

// amount is a non-negative integer written as a JSON string, so no reader rounds it.
type amount struct{ big.Int }

func (a *amount) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return errors.New("an amount must be a decimal string")
	}
	if !decimal.MatchString(s) {
		return fmt.Errorf("amount %q is not a whole number", s)
	}
	a.SetString(s, 10)
	return nil
}

var (
	decimal     = regexp.MustCompile(`^(0|[1-9][0-9]{0,77})$`)
	networkName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

func loadConfig(dir, network string) (config, error) {
	if !networkName.MatchString(network) {
		return config{}, fmt.Errorf("network name %q must match %s", network, networkName)
	}
	b, err := os.ReadFile(filepath.Join(dir, "config", network+".json")) // #nosec G304 -- operator-chosen directory, checked name
	if err != nil {
		return config{}, err
	}
	var c config
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return config{}, fmt.Errorf("deployment config: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return config{}, errors.New("deployment config: trailing data")
	}
	lc := c.LightClient
	switch {
	case c.Network != network:
		return config{}, fmt.Errorf("deployment config is for %q, not %q", c.Network, network)
	case c.SepoliaChainID == 0 || c.SepoliaChainID == 1 || c.CosmosChainID == "":
		return config{}, errors.New("deployment config: a testnet chain ID is required for both chains")
	case lc.TrustingPeriod == 0 || lc.ChallengeWindow == 0 || lc.MaxClockDrift == 0 || lc.MinBond.Sign() == 0 || c.RateLimit.Sign() == 0:
		return config{}, errors.New("deployment config: light-client parameters and the rate limit must be positive")
	case lc.ChallengeWindow >= lc.TrustingPeriod:
		return config{}, errors.New("deployment config: the challenge window must be shorter than the trusting period")
	}
	return c, nil
}

// record is what a deployment did (deployments/records/<network>.json): written after every
// step so an interrupted run continues where it stopped, and committed as the public account
// of how the contracts were created and which checkpoints they trust.
type record struct {
	Network        string            `json:"network"`
	SepoliaChainID uint64            `json:"sepolia_chain_id"`
	CosmosChainID  string            `json:"cosmos_chain_id"`
	Commit         string            `json:"commit"`
	SepoliaOwner   string            `json:"sepolia_owner"`
	CosmosOwner    string            `json:"cosmos_owner"`
	Code           map[string]code   `json:"code"`
	Contracts      map[string]string `json:"contracts"`
	StartBlock     uint64            `json:"start_block"`
	StartHeight    uint64            `json:"start_height"`
	Checkpoints    checkpoints       `json:"checkpoints"`
	Txs            []step            `json:"transactions"`
	path           string
}

type code struct {
	ID       uint64 `json:"id"`
	Checksum string `json:"sha256"`
}

type checkpoints struct {
	Tendermint struct {
		Height uint64 `json:"height"`
		Hash   string `json:"block_hash"`
		Time   string `json:"time"`
	} `json:"tendermint"`
	Ethereum struct {
		Slot      uint64 `json:"slot"`
		BlockRoot string `json:"block_root"`
	} `json:"ethereum"`
}

type step struct {
	Name  string `json:"name"`
	Chain string `json:"chain"`
	Tx    string `json:"tx"`
	Gas   uint64 `json:"gas_used"`
}

func openRecord(dir string, c config) (*record, error) {
	r := &record{
		Network: c.Network, SepoliaChainID: c.SepoliaChainID, CosmosChainID: c.CosmosChainID,
		Code: map[string]code{}, Contracts: map[string]string{}, path: filepath.Join(dir, "records", c.Network+".json"),
	}
	b, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("deployment record %s: %w", r.path, err)
	}
	if r.Network != c.Network || r.SepoliaChainID != c.SepoliaChainID || r.CosmosChainID != c.CosmosChainID {
		return nil, fmt.Errorf("deployment record %s is for other chains; move it away to start a new deployment", r.path)
	}
	return r, nil
}

func (r *record) save() error { return writeJSON(r.path, r) }

// writeJSON replaces path in one step, so an interrupted write cannot leave half a file.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- public files
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil { // #nosec G306 -- public files
		return err
	}
	return os.Rename(tmp, path)
}
