// Package deployments loads deployments/<network>.json: the contract addresses and
// starting points of one Tessera deployment. Deploy tooling writes it; the relayer and
// the website read it. Nothing about a deployment is hard-coded.
package deployments

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/btcsuite/btcd/btcutil/bech32"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// FormatVersion is the manifest format this package reads.
const FormatVersion = 2

// NeutronPrefix is the bech32 prefix of Neutron accounts and contracts.
const NeutronPrefix = "neutron"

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

// Neutron is the CosmWasm side.
type Neutron struct {
	ChainID     string      `json:"chain_id"`
	Domain      common.Hash `json:"domain"`
	StartHeight uint64      `json:"start_height"`
	Contracts   struct {
		Outbox         string `json:"outbox"`
		Inbox          string `json:"inbox"`
		EthLightClient string `json:"eth_light_client"`
		BridgeMint     string `json:"bridge_mint"`
	} `json:"contracts"`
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
		if _, err := NeutronContract(a); err != nil {
			errs = append(errs, fmt.Errorf("neutron.contracts.%s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// NeutronAccount decodes a neutron1… address to its bytes: 20 for accounts, 32 for contracts.
func NeutronAccount(addr string) ([]byte, error) {
	hrp, data, err := bech32.Decode(addr)
	if err != nil {
		return nil, fmt.Errorf("address %q is not bech32: %w", addr, err)
	}
	if hrp != NeutronPrefix {
		return nil, fmt.Errorf("address %q has prefix %q, expected %q", addr, hrp, NeutronPrefix)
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

// NeutronContract decodes a contract address, which is always 32 bytes (SPEC §4.2).
func NeutronContract(addr string) ([]byte, error) {
	b, err := NeutronAccount(addr)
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
