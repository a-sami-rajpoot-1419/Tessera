package deployments

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Contract addresses of the local devnet (real bech32, 32 bytes).
const (
	devOutbox     = "neutron1hzz0s0ucrhdp6tue2lxk3c03nj6f60qy463we7lgx0wudd72ctmsw8xeng"
	devBridgeMint = "neutron19h0d6k4mtxw5qjr0aretjy9kwyem0hxclf88ka2uwjn47e90mqrqugwanh"
	devEthClient  = "neutron16sxavw8h0uqe565e5t7f9t72dxh8cr8d6ca8mq5xt9nn3djwy5ksrw3uag"
)

func validManifest() map[string]any {
	return map[string]any{
		"network": "devnet",
		"version": 2,
		"sepolia": map[string]any{
			"chain_id": 31337, "domain": "0x318e51c37247d03bad135571413b06a083591bcc680967d80bf587ac928cf369",
			"start_block": 0,
			"contracts": map[string]any{
				"outbox": "0x0000000000000000000000000000000000000001", "inbox": "0x0000000000000000000000000000000000000002",
				"tendermint_light_client": "0x0000000000000000000000000000000000000003",
				"bond_manager":            "0x0000000000000000000000000000000000000004",
				"bridge_vault":            "0x0000000000000000000000000000000000000005",
				"tusdc":                   "0x0000000000000000000000000000000000000006",
			},
		},
		"neutron": map[string]any{
			"chain_id": "tessera-local-1", "domain": "0x680d87c9ef30e72f2b07db463c368915636b2aa4f9e559aa1caea1b9ab9d4da1",
			"start_height": 1,
			"chain": map[string]any{
				"name": "Neutron", "bech32_prefix": "neutron", "fee_denom": "untrn", "fee_symbol": "NTRN",
				"fee_decimals": 6, "gas_price": "0.01",
			},
			"contracts": map[string]any{
				"outbox": devOutbox, "inbox": devEthClient, "eth_light_client": devEthClient, "bridge_mint": devBridgeMint,
			},
		},
	}
}

func chainOf(m map[string]any) map[string]any {
	return m["neutron"].(map[string]any)["chain"].(map[string]any)
}

func encode(t *testing.T, m map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	require.NoError(t, err)
	return b
}

func TestDomainsMatchTheSpecTable(t *testing.T) {
	for caip2, want := range map[string]string{
		"eip155:11155111":        "0xafa90c317deacd3d68f330a30f96e4fa7736e35e8d1426b2e1b2c04bce1c2fb7",
		"cosmos:pion-1":          "0x3f84bc396ef567e53d1f75cb91f8e8db407010452825929f9882e4e59a5c9695",
		"eip155:31337":           "0x318e51c37247d03bad135571413b06a083591bcc680967d80bf587ac928cf369",
		"cosmos:tessera-local-1": "0x680d87c9ef30e72f2b07db463c368915636b2aa4f9e559aa1caea1b9ab9d4da1",
	} {
		require.Equal(t, want, Domain(caip2).Hex(), caip2)
	}
}

func TestLoadValidManifest(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "devnet.json"), encode(t, validManifest()), 0o600))
	d, err := Load(dir, "devnet")
	require.NoError(t, err)
	require.Equal(t, uint64(31337), d.Sepolia.ChainID)
	require.Equal(t, devOutbox, d.Neutron.Contracts.Outbox)

	_, err = Load(dir, "testnet")
	require.Error(t, err, "missing file")
	_, err = Load(dir, "../devnet")
	require.ErrorContains(t, err, "network name")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "other.json"), encode(t, validManifest()), 0o600))
	_, err = Load(dir, "other")
	require.ErrorContains(t, err, `network is "devnet"`)
}

func TestManifestValidation(t *testing.T) {
	cases := map[string]struct {
		edit func(m map[string]any)
		want string
	}{
		"unknown field": {func(m map[string]any) { m["sepolia"].(map[string]any)["outboxx"] = "0x1" }, "unknown field"},
		"old format":    {func(m map[string]any) { m["version"] = 1 }, "version is 1"},
		"sepolia domain of another chain": {func(m map[string]any) {
			m["sepolia"].(map[string]any)["chain_id"] = 11155111
		}, "sepolia.domain"},
		"neutron domain of another chain": {func(m map[string]any) {
			m["neutron"].(map[string]any)["chain_id"] = "pion-1"
		}, "neutron.domain"},
		"zero evm address": {func(m map[string]any) {
			m["sepolia"].(map[string]any)["contracts"].(map[string]any)["inbox"] = "0x0000000000000000000000000000000000000000"
		}, "sepolia.contracts.inbox is missing"},
		"missing evm address": {func(m map[string]any) {
			delete(m["sepolia"].(map[string]any)["contracts"].(map[string]any), "tusdc")
		}, "sepolia.contracts.tusdc is missing"},
		"account, not contract": {func(m map[string]any) {
			m["neutron"].(map[string]any)["contracts"].(map[string]any)["outbox"] = "neutron1qegtv9h7xg5xr8us2m9yk5tqw0pjgx5gszg6dc"
		}, "is 20 bytes, expected 32"},
		"wrong prefix": {func(m map[string]any) {
			m["neutron"].(map[string]any)["contracts"].(map[string]any)["inbox"] = "cosmos1hzz0s0ucrhdp6tue2lxk3c03nj6f60qy463we7lgx0wudd72ctmsw8xeng"
		}, "neutron.contracts.inbox"},
		"zero start height": {func(m map[string]any) { m["neutron"].(map[string]any)["start_height"] = 0 }, "start_height"},
		"no chain section":  {func(m map[string]any) { delete(m["neutron"].(map[string]any), "chain") }, "bech32_prefix"},
		"another prefix":    {func(m map[string]any) { chainOf(m)["bech32_prefix"] = "fetch" }, "expected \"fetch\""},
		"zero gas price":    {func(m map[string]any) { chainOf(m)["gas_price"] = "0.0" }, "out of range"},
		"signed gas price":  {func(m map[string]any) { chainOf(m)["gas_price"] = "-1" }, "not a decimal"},
		"huge gas price":    {func(m map[string]any) { chainOf(m)["gas_price"] = "1000000000001" }, "out of range"},
		"bad fee denom":     {func(m map[string]any) { chainOf(m)["fee_denom"] = "a b" }, "fee_denom"},
		"rpc without rest":  {func(m map[string]any) { chainOf(m)["rpc"] = "https://rpc.example" }, "both rpc and rest"},
		"plain http wallet": {func(m map[string]any) { chainOf(m)["rpc"], chainOf(m)["rest"] = "http://a", "https://b" }, "https URL"},
	}
	for name, c := range cases {
		m := validManifest()
		c.edit(m)
		_, err := Parse(encode(t, m))
		require.Error(t, err, name)
		require.True(t, strings.Contains(err.Error(), c.want), "%s: %v", name, err)
	}
}

func TestNeutronAddresses(t *testing.T) {
	n := Neutron{Chain: CosmosChain{Bech32Prefix: "neutron"}}
	b, err := n.Contract(devOutbox)
	require.NoError(t, err)
	require.Len(t, b, 32)
	_, err = n.Account("neutron1hzz0s0ucrhdp6tue2lxk3c03nj6f60qy463we7lgx0wudd72ctmsw8xenh") // checksum broken
	require.Error(t, err)
}

func TestGasPriceFee(t *testing.T) {
	for _, c := range []struct {
		price     string
		gas, want uint64
	}{
		{"0.01", 100, 1},
		{"0.01", 101, 2}, // rounded up, never below the chain's minimum
		{"0.0055", 1_000_000, 5500},
		{"1000000000", 10_000_000, 10_000_000_000_000_000}, // 18-decimal denoms
		{"1000000000000", 10_000_000, 10_000_000_000_000_000_000},
	} {
		var g GasPrice
		require.NoError(t, g.UnmarshalText([]byte(c.price)), c.price)
		require.Equal(t, c.want, g.Fee(c.gas), c.price)
		text, err := g.MarshalText()
		require.NoError(t, err)
		require.Equal(t, c.price, string(text))
	}
}
