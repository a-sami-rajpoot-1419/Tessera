package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/deployments"
)

// manifest builds deployments/<network>.json from the record, and passes it through the
// parser the relayer uses.
func (d *deployer) manifest() (*deployments.Deployment, error) {
	c := d.rec.Contracts
	for _, name := range []string{
		"sepolia_outbox", "sepolia_inbox", "tendermint_light_client", "bond_manager", "bridge_vault", "tusdc",
		"cosmos_outbox", "cosmos_inbox", "eth_light_client", "bridge_mint",
	} {
		if c[name] == "" {
			return nil, fmt.Errorf("the deployment is incomplete: no %s yet; run without -check to continue it", name)
		}
	}
	dep := &deployments.Deployment{Network: d.cfg.Network, Version: deployments.FormatVersion}
	s, n := &dep.Sepolia, &dep.Neutron
	s.ChainID, s.StartBlock = d.cfg.SepoliaChainID, d.rec.StartBlock
	n.ChainID, n.StartHeight, n.Chain = d.cfg.CosmosChainID, d.rec.StartHeight, d.cfg.Chain
	s.Domain, n.Domain = d.domains()
	s.Contracts.Outbox = common.HexToAddress(c["sepolia_outbox"])
	s.Contracts.Inbox = common.HexToAddress(c["sepolia_inbox"])
	s.Contracts.TendermintLightClient = common.HexToAddress(c["tendermint_light_client"])
	s.Contracts.BondManager = common.HexToAddress(c["bond_manager"])
	s.Contracts.BridgeVault = common.HexToAddress(c["bridge_vault"])
	s.Contracts.TUSDC = common.HexToAddress(c["tusdc"])
	n.Contracts.Outbox, n.Contracts.Inbox = c["cosmos_outbox"], c["cosmos_inbox"]
	n.Contracts.EthLightClient, n.Contracts.BridgeMint = c["eth_light_client"], c["bridge_mint"]
	raw, err := json.Marshal(dep)
	if err != nil {
		return nil, err
	}
	return deployments.Parse(raw)
}

// verify reads the contracts back from both chains and compares every address, domain and
// parameter that connects them with what was meant. A mismatch means a bridge that would
// strand or refuse transfers, so no manifest is written.
func (d *deployer) verify(ctx context.Context, dep *deployments.Deployment) error {
	s, n := dep.Sepolia.Contracts, &dep.Neutron
	b32 := func(addr string) (common.Hash, error) {
		b, err := n.Contract(addr)
		return common.BytesToHash(b), err
	}
	nOutbox, err := b32(n.Contracts.Outbox)
	if err != nil {
		return err
	}
	nMint, err := b32(n.Contracts.BridgeMint)
	if err != nil {
		return err
	}
	lc := d.cfg.LightClient
	owner := d.sender.Address()
	for _, c := range []struct {
		contract string
		at       common.Address
		method   string
		args     []any
		want     string
	}{
		{contracts.TendermintLightClient, s.TendermintLightClient, "chainIdHash", nil, crypto.Keccak256Hash([]byte(n.ChainID)).Hex()},
		{contracts.TendermintLightClient, s.TendermintLightClient, "trustingPeriod", nil, strconv.FormatUint(lc.TrustingPeriod, 10)},
		{contracts.TendermintLightClient, s.TendermintLightClient, "maxClockDrift", nil, strconv.FormatUint(lc.MaxClockDrift, 10)},
		{contracts.TendermintLightClient, s.TendermintLightClient, "challengeWindow", nil, strconv.FormatUint(lc.ChallengeWindow, 10)},
		{contracts.TendermintLightClient, s.TendermintLightClient, "frozen", nil, "false"},
		{contracts.TendermintLightClient, s.TendermintLightClient, "guardian", nil, owner.Hex()},
		{contracts.TendermintLightClient, s.TendermintLightClient, "owner", nil, owner.Hex()},
		{contracts.TendermintLightClient, s.TendermintLightClient, "bonds", nil, s.BondManager.Hex()},
		{contracts.BondManager, s.BondManager, "lightClient", nil, s.TendermintLightClient.Hex()},
		{contracts.BondManager, s.BondManager, "minBond", nil, lc.MinBond.String()},
		{contracts.Outbox, s.Outbox, "localDomain", nil, dep.Sepolia.Domain.Hex()},
		{contracts.Outbox, s.Outbox, "isApp", []any{s.BridgeVault}, "true"},
		{contracts.Outbox, s.Outbox, "owner", nil, owner.Hex()},
		{contracts.Inbox, s.Inbox, "localDomain", nil, dep.Sepolia.Domain.Hex()},
		{contracts.Inbox, s.Inbox, "remoteDomain", nil, n.Domain.Hex()},
		{contracts.Inbox, s.Inbox, "remoteOutbox", nil, nOutbox.Hex()},
		{contracts.Inbox, s.Inbox, "lightClient", nil, s.TendermintLightClient.Hex()},
		{contracts.BridgeVault, s.BridgeVault, "token", nil, s.TUSDC.Hex()},
		{contracts.BridgeVault, s.BridgeVault, "outbox", nil, s.Outbox.Hex()},
		{contracts.BridgeVault, s.BridgeVault, "inbox", nil, s.Inbox.Hex()},
		{contracts.BridgeVault, s.BridgeVault, "remoteDomain", nil, n.Domain.Hex()},
		{contracts.BridgeVault, s.BridgeVault, "remoteApp", nil, nMint.Hex()},
		{contracts.BridgeVault, s.BridgeVault, "rateLimitCapacity", nil, d.cfg.RateLimit.String()},
		{contracts.BridgeVault, s.BridgeVault, "owner", nil, owner.Hex()},
	} {
		out, err := d.sep.Call(ctx, c.at, contracts.MustABI(c.contract), c.method, c.args...)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", c.contract, c.method, err)
		}
		if got := show(out[0]); got != c.want {
			return fmt.Errorf("%s.%s is %s, expected %s", c.contract, c.method, got, c.want)
		}
	}
	me := d.signer.Address()
	local, remote := plainHex(n.Domain), plainHex(dep.Sepolia.Domain)
	for _, c := range []struct {
		at   string
		want map[string]string
	}{
		{n.Contracts.Outbox, map[string]string{"local_domain": local, "owner": me}},
		{n.Contracts.Inbox, map[string]string{
			"local_domain": local, "remote_domain": remote, "light_client": n.Contracts.EthLightClient,
			"remote_outbox": common.Bytes2Hex(s.Outbox.Bytes()),
		}},
		{n.Contracts.EthLightClient, map[string]string{"owner": me}},
		{n.Contracts.BridgeMint, map[string]string{
			"denom": "factory/" + n.Contracts.BridgeMint + "/tusdc", "outbox": n.Contracts.Outbox, "inbox": n.Contracts.Inbox,
			"remote_domain": remote, "remote_app": plainHex(app32(s.BridgeVault.Hex())), "owner": me, "guardian": me,
			"rate_limit_capacity": d.cfg.RateLimit.String(),
		}},
	} {
		raw, err := d.neu.SmartQuery(ctx, c.at, []byte(`{"config":{}}`))
		if err != nil {
			return fmt.Errorf("config of %s: %w", c.at, err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			return err
		}
		for k, want := range c.want {
			if got[k] != want {
				return fmt.Errorf("%s: %s is %v, expected %s", c.at, k, got[k], want)
			}
		}
	}
	on, err := d.appRegistered(ctx, n.Contracts.BridgeMint)
	if err != nil {
		return err
	}
	if !on {
		return fmt.Errorf("the outbox does not accept bridge-mint %s", n.Contracts.BridgeMint)
	}
	return nil
}

// show writes an ABI value the way the expected values above are written.
func show(v any) string {
	switch t := v.(type) {
	case common.Address:
		return t.Hex()
	case [32]byte:
		return common.Hash(t).Hex()
	case *big.Int:
		return t.String()
	default:
		return fmt.Sprint(t)
	}
}
