// Package deployments loads deployments/<network>.json: the contract addresses and
// starting points of one Tessera deployment. Deploy tooling writes it; the relayer and
// the website read it. Nothing about a deployment is hard-coded.
package deployments

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/btcsuite/btcd/btcutil/bech32"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// FormatVersion is the manifest format this package reads.
const FormatVersion = 2

// Deployment is one network's manifest.
type Deployment struct {
	Network string  `json:"network"`
	Version int     `json:"version"`
	Sepolia Sepolia `json:"sepolia"`
	Neutron Neutron `json:"neutron"`
}

// Sepolia is the EVM side. ChainID is the EIP-155 chain ID (31337 on the local anvil).
type Sepolia struct {
	ChainID    uint64      `json:"chain_id"`
	Domain     common.Hash `json:"domain"`
	StartBlock uint64      `json:"start_block"`
	Contracts  struct {
		Outbox                common.Address `json:"outbox"`
		Inbox                 common.Address `json:"inbox"`
		TendermintLightClient common.Address `json:"tendermint_light_client"`
		BondManager           common.Address `json:"bond_manager"`
		BridgeVault           common.Address `json:"bridge_vault"`
		TUSDC                 common.Address `json:"tusdc"`
	} `json:"contracts"`
}

// Neutron is the CosmWasm side: a Neutron chain, or another chain that meets SPEC §2.1.
// Chain says which one it is; code and storage call the side "neutron" either way.
type Neutron struct {
	ChainID     string      `json:"chain_id"`
	Domain      common.Hash `json:"domain"`
	StartHeight uint64      `json:"start_height"`
	Chain       CosmosChain `json:"chain"`
	Contracts   struct {
		Outbox         string `json:"outbox"`
		Inbox          string `json:"inbox"`
		EthLightClient string `json:"eth_light_client"`
		BridgeMint     string `json:"bridge_mint"`
	} `json:"contracts"`
}

// CosmosChain is what differs between the chains that can host the CosmWasm side.
type CosmosChain struct {
	Name         string   `json:"name"`          // shown to people, e.g. "Neutron"
	Bech32Prefix string   `json:"bech32_prefix"` // of accounts and contracts
	FeeDenom     string   `json:"fee_denom"`     // base denom that pays gas
	FeeSymbol    string   `json:"fee_symbol"`    // its display name
	FeeDecimals  int      `json:"fee_decimals"`
	GasPrice     GasPrice `json:"gas_price"` // fee_denom per unit of gas
	// Public endpoints a wallet that does not know the chain can add it with. Optional: the
	// relayer and the website use their own configured endpoints, never these.
	RPC  string `json:"rpc,omitempty"`
	REST string `json:"rest,omitempty"`
	// ExplorerTx plus a transaction hash is that transaction's page. Optional.
	ExplorerTx string `json:"explorer_tx,omitempty"`
}

// GasPrice is a decimal price per unit of gas, kept exact as Num/Den.
type GasPrice struct{ Num, Den uint64 }

// maxGasPriceNum keeps Num × gas inside a uint64 for any transaction the relayer sends.
const maxGasPriceNum = 1_000_000_000_000

var gasPriceFormat = regexp.MustCompile(`^(0|[1-9][0-9]{0,12})(\.[0-9]{1,9})?$`)

// UnmarshalText parses "0.01" or "1000000000".
func (g *GasPrice) UnmarshalText(b []byte) error {
	s := string(b)
	if !gasPriceFormat.MatchString(s) {
		return fmt.Errorf("gas price %q is not a decimal number", s)
	}
	whole, frac, _ := strings.Cut(s, ".")
	num, err := strconv.ParseUint(whole+frac, 10, 64)
	if err != nil {
		return fmt.Errorf("gas price %q: %w", s, err)
	}
	if num == 0 || num > maxGasPriceNum {
		return fmt.Errorf("gas price %q is out of range", s)
	}
	g.Num, g.Den = num, 1
	for range frac {
		g.Den *= 10
	}
	return nil
}

// MarshalText writes the price as UnmarshalText reads it.
func (g GasPrice) MarshalText() ([]byte, error) {
	if g.Den == 0 {
		return nil, errors.New("gas price is not set")
	}
	places := len(strconv.FormatUint(g.Den, 10)) - 1
	return []byte(new(big.Rat).SetFrac(new(big.Int).SetUint64(g.Num), new(big.Int).SetUint64(g.Den)).FloatString(places)), nil
}

// Fee is the fee for gas units, rounded up.
func (g GasPrice) Fee(gas uint64) uint64 { return (gas*g.Num + g.Den - 1) / g.Den }

var (
	bech32Prefix = regexp.MustCompile(`^[a-z]{1,20}$`)
	denomFormat  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9/:._-]{2,127}$`) // the Cosmos SDK's rule
	symbolFormat = regexp.MustCompile(`^[A-Z0-9]{1,16}$`)
	chainName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .-]{0,31}$`)
)

func (c CosmosChain) validate() []error {
	var errs []error
	if !chainName.MatchString(c.Name) {
		errs = append(errs, fmt.Errorf("neutron.chain.name %q must match %s", c.Name, chainName))
	}
	if !bech32Prefix.MatchString(c.Bech32Prefix) {
		errs = append(errs, fmt.Errorf("neutron.chain.bech32_prefix %q must match %s", c.Bech32Prefix, bech32Prefix))
	}
	if !denomFormat.MatchString(c.FeeDenom) {
		errs = append(errs, fmt.Errorf("neutron.chain.fee_denom %q is not a denom", c.FeeDenom))
	}
	if !symbolFormat.MatchString(c.FeeSymbol) {
		errs = append(errs, fmt.Errorf("neutron.chain.fee_symbol %q must match %s", c.FeeSymbol, symbolFormat))
	}
	if c.FeeDecimals < 0 || c.FeeDecimals > 18 {
		errs = append(errs, fmt.Errorf("neutron.chain.fee_decimals is %d, expected 0 to 18", c.FeeDecimals))
	}
	if c.GasPrice.Den == 0 {
		errs = append(errs, errors.New("neutron.chain.gas_price is missing"))
	}
	if (c.RPC == "") != (c.REST == "") {
		errs = append(errs, errors.New("neutron.chain needs both rpc and rest, or neither"))
	}
	for name, v := range map[string]string{"rpc": c.RPC, "rest": c.REST, "explorer_tx": c.ExplorerTx} {
		if u, err := url.Parse(v); v != "" && (err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil) {
			errs = append(errs, fmt.Errorf("neutron.chain.%s must be a public https URL", name))
		}
	}
	return errs
}

var networkName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Load reads and validates dir/<network>.json.
func Load(dir, network string) (*Deployment, error) {
	if !networkName.MatchString(network) {
		return nil, fmt.Errorf("network name %q must match %s", network, networkName)
	}
	path := filepath.Join(dir, network+".json")
	raw, err := os.ReadFile(path) // #nosec G304 -- the name is validated above; dir is operator config
	if err != nil {
		return nil, fmt.Errorf("read deployment manifest: %w", err)
	}
	d, err := Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if d.Network != network {
		return nil, fmt.Errorf("%s: network is %q, expected %q", path, d.Network, network)
	}
	return d, nil
}

// Parse decodes and validates a manifest. Unknown fields are refused, so a typo cannot
// silently leave an address unset.
func Parse(raw []byte) (*Deployment, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var d Deployment
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("decode deployment manifest: %w", err)
	}
	if dec.More() {
		return nil, errors.New("decode deployment manifest: trailing data")
	}
	if err := d.validate(); err != nil {
		return nil, err
	}
	return &d, nil
}

// Domain is keccak256 of a chain's CAIP-2 identifier (SPEC §4.1).
func Domain(caip2 string) common.Hash {
	return crypto.Keccak256Hash([]byte(caip2))
}

func (d *Deployment) validate() error {
	var errs []error
	if d.Version != FormatVersion {
		errs = append(errs, fmt.Errorf("version is %d, this relayer reads %d", d.Version, FormatVersion))
	}
	if !networkName.MatchString(d.Network) {
		errs = append(errs, fmt.Errorf("network %q must match %s", d.Network, networkName))
	}

	s := d.Sepolia
	if s.ChainID == 0 {
		errs = append(errs, errors.New("sepolia.chain_id is missing"))
	} else if want := Domain(fmt.Sprintf("eip155:%d", s.ChainID)); s.Domain != want {
		errs = append(errs, fmt.Errorf("sepolia.domain is %s, but keccak256(\"eip155:%d\") is %s", s.Domain, s.ChainID, want))
	}
	for name, a := range map[string]common.Address{
		"outbox": s.Contracts.Outbox, "inbox": s.Contracts.Inbox,
		"tendermint_light_client": s.Contracts.TendermintLightClient,
		"bond_manager":            s.Contracts.BondManager, "bridge_vault": s.Contracts.BridgeVault,
		"tusdc": s.Contracts.TUSDC,
	} {
		if a == (common.Address{}) {
			errs = append(errs, fmt.Errorf("sepolia.contracts.%s is missing", name))
		}
	}

	n := d.Neutron
	errs = append(errs, n.Chain.validate()...)
	if n.ChainID == "" || strings.ContainsAny(n.ChainID, " \t\n") {
		errs = append(errs, fmt.Errorf("neutron.chain_id %q is invalid", n.ChainID))
	} else if want := Domain("cosmos:" + n.ChainID); n.Domain != want {
		errs = append(errs, fmt.Errorf("neutron.domain is %s, but keccak256(\"cosmos:%s\") is %s", n.Domain, n.ChainID, want))
	}
	if n.StartHeight == 0 {
		errs = append(errs, errors.New("neutron.start_height must be at least 1"))
	}
	for name, a := range map[string]string{
		"outbox": n.Contracts.Outbox, "inbox": n.Contracts.Inbox,
		"eth_light_client": n.Contracts.EthLightClient, "bridge_mint": n.Contracts.BridgeMint,
	} {
		if _, err := n.Contract(a); err != nil {
			errs = append(errs, fmt.Errorf("neutron.contracts.%s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// Account decodes an address of this chain to its bytes: 20 for accounts, 32 for contracts.
func (n *Neutron) Account(addr string) ([]byte, error) {
	hrp, data, err := bech32.Decode(addr)
	if err != nil {
		return nil, fmt.Errorf("address %q is not bech32: %w", addr, err)
	}
	if hrp != n.Chain.Bech32Prefix {
		return nil, fmt.Errorf("address %q has prefix %q, expected %q", addr, hrp, n.Chain.Bech32Prefix)
	}
	b, err := bech32.ConvertBits(data, 5, 8, false)
	if err != nil {
		return nil, fmt.Errorf("address %q: %w", addr, err)
	}
	if len(b) != 20 && len(b) != 32 {
		return nil, fmt.Errorf("address %q is %d bytes, expected 20 or 32", addr, len(b))
	}
	return b, nil
}

// Contract decodes a contract address, which is always 32 bytes (SPEC §4.2).
func (n *Neutron) Contract(addr string) ([]byte, error) {
	b, err := n.Account(addr)
	if err != nil {
		return nil, err
	}
	if len(b) != 32 {
		return nil, fmt.Errorf("contract address %q is %d bytes, expected 32", addr, len(b))
	}
	return b, nil
}

// EVMApp returns a contract's 32-byte application address (SPEC §4.2): EVM addresses
// left-padded, Neutron contracts as is.
func EVMApp(a common.Address) [32]byte {
	var out [32]byte
	copy(out[12:], a.Bytes())
	return out
}
