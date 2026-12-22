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
			"contracts": map[string]any{
				"outbox": devOutbox, "inbox": devEthClient, "eth_light_client": devEthClient, "bridge_mint": devBridgeMint,
			},
		},
	}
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
	b, err := NeutronContract(devOutbox)
	require.NoError(t, err)
	require.Len(t, b, 32)
	_, err = NeutronAccount("neutron1hzz0s0ucrhdp6tue2lxk3c03nj6f60qy463we7lgx0wudd72ctmsw8xenh") // checksum broken
	require.Error(t, err)
}
