package config

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func env(over map[string]string) func(string) string {
	base := map[string]string{
		"TESSERA_ENV":             "testnet",
		"TESSERA_NETWORK":         "testnet",
		"TESSERA_DEPLOYMENTS_DIR": "/srv/tessera/deployments",
		"TESSERA_OPERATOR":        "operator-a",
		"TESSERA_HTTP_ADDR":       "127.0.0.1:9100",
		"TESSERA_POLL_INTERVAL":   "5s",
		"SEPOLIA_RPC_URL":         "https://eth-sepolia.example/v2/sEcReTkEy",
		"NEUTRON_RPC_URL":         "https://rpc.neutron.example",
		"TESSERA_DATABASE_URL":    "postgres://tessera_relayer.ref:pA55w0rd@pooler.example:5432/postgres?sslmode=require",
	}
	for k, v := range over {
		base[k] = v
	}
	return func(k string) string { return base[k] }
}

func TestLoadValid(t *testing.T) {
	c, err := Load(env(nil), "indexer")
	require.NoError(t, err)
	require.Equal(t, Testnet, c.Env)
	require.Equal(t, []Role{RoleIndexer}, c.Roles)
	require.Equal(t, 5*time.Second, c.PollInterval)
}

func TestLoadListsEveryProblemWithoutEchoingSecrets(t *testing.T) {
	_, err := Load(env(map[string]string{
		"TESSERA_OPERATOR":      "Operator A",
		"TESSERA_DATABASE_URL":  "",
		"SEPOLIA_RPC_URL":       "http://eth-sepolia.example/v2/sEcReTkEy",
		"TESSERA_POLL_INTERVAL": "10ms",
	}), "indexer")
	require.Error(t, err)
	msg := err.Error()
	for _, want := range []string{"TESSERA_OPERATOR", "TESSERA_DATABASE_URL is not set", "SEPOLIA_RPC_URL: a testnet deployment must use https", "TESSERA_POLL_INTERVAL"} {
		require.Contains(t, msg, want)
	}
	require.False(t, strings.Contains(msg, "sEcReTkEy"))
}

func TestOnlyDevnetMayUseLocalOrPlaintextEndpoints(t *testing.T) {
	local := map[string]string{
		"SEPOLIA_RPC_URL":      "http://127.0.0.1:8545",
		"NEUTRON_RPC_URL":      "http://localhost:26657",
		"TESSERA_DATABASE_URL": "postgres://postgres@127.0.0.1:55432/postgres?sslmode=disable",
	}
	_, err := Load(env(local), "indexer")
	require.Error(t, err)
	for _, key := range []string{"SEPOLIA_RPC_URL", "NEUTRON_RPC_URL", "TESSERA_DATABASE_URL"} {
		require.Contains(t, err.Error(), key)
	}
	local["TESSERA_ENV"] = "devnet"
	_, err = Load(env(local), "indexer")
	require.NoError(t, err)

	_, err = Load(env(map[string]string{"TESSERA_DATABASE_URL": "postgres://u:p@db.example/postgres"}), "indexer")
	require.ErrorContains(t, err, "sslmode")
	_, err = Load(env(map[string]string{"NEUTRON_RPC_URL": "ftp://rpc.example"}), "indexer")
	require.ErrorContains(t, err, "scheme")
	_, err = Load(env(map[string]string{"TESSERA_ENV": "mainnet"}), "indexer")
	require.ErrorContains(t, err, "TESSERA_ENV")
}

func TestParseRoles(t *testing.T) {
	r, err := ParseRoles(" indexer ")
	require.NoError(t, err)
	require.Equal(t, []Role{RoleIndexer}, r)
	for in, want := range map[string]string{
		"":                "--roles is empty",
		"indexer,indexer": "listed twice",
		"admin":           "unknown role",
	} {
		_, err := ParseRoles(in)
		require.ErrorContains(t, err, want, in)
	}
}

func TestRoleSecretsAreRequiredOnlyByTheRolesThatUseThem(t *testing.T) {
	c, err := Load(env(nil), "indexer")
	require.NoError(t, err)
	require.Empty(t, c.EVMKey)
	require.Empty(t, c.NeutronMnemonic)

	_, err = Load(env(nil), "watcher,eth-updater")
	require.Error(t, err)
	for _, want := range []string{"RELAYER_EVM_PRIVATE_KEY is not set", "RELAYER_NEUTRON_MNEMONIC is not set", "SEPOLIA_BEACON_URL is not set"} {
		require.Contains(t, err.Error(), want)
	}

	key := "0x" + strings.Repeat("ab", 32)
	words := strings.TrimSpace(strings.Repeat("abandon ", 11) + "about")
	c, err = Load(env(map[string]string{
		"RELAYER_EVM_PRIVATE_KEY":  key,
		"RELAYER_NEUTRON_MNEMONIC": words,
		"SEPOLIA_BEACON_URL":       "https://beacon.example",
	}), "indexer,header-relay,watcher,eth-updater,executor")
	require.NoError(t, err)
	require.True(t, c.Has(RoleExecutor))
	require.Equal(t, key, c.EVMKey)

	_, err = Load(env(map[string]string{
		"RELAYER_EVM_PRIVATE_KEY":  "0x" + strings.Repeat("zz", 32),
		"RELAYER_NEUTRON_MNEMONIC": "secret words",
	}), "executor")
	require.Error(t, err)
	require.Contains(t, err.Error(), "must be 32 bytes of hex")
	require.Contains(t, err.Error(), "12 or 24 words")
	require.NotContains(t, err.Error(), "zz")
	require.NotContains(t, err.Error(), "secret words")
}

func TestReportURLIsOptionalAndNeedsTheSigningKey(t *testing.T) {
	c, err := Load(env(nil), "indexer")
	require.NoError(t, err)
	require.Empty(t, c.ReportURL)

	_, err = Load(env(map[string]string{"TESSERA_REPORT_URL": "https://network.tessera.example"}), "indexer")
	require.ErrorContains(t, err, "RELAYER_EVM_PRIVATE_KEY is not set", "reports are signed with the bonded key")

	key := "0x" + strings.Repeat("ab", 32)
	c, err = Load(env(map[string]string{"TESSERA_REPORT_URL": "https://network.tessera.example", "RELAYER_EVM_PRIVATE_KEY": key}), "indexer")
	require.NoError(t, err)
	require.Equal(t, key, c.EVMKey)

	for _, bad := range []string{"http://network.tessera.example", "https://localhost:3000", "ftp://x.example"} {
		_, err = Load(env(map[string]string{"TESSERA_REPORT_URL": bad, "RELAYER_EVM_PRIVATE_KEY": key}), "indexer")
		require.ErrorContains(t, err, "TESSERA_REPORT_URL", bad)
	}
	_, err = Load(env(map[string]string{"TESSERA_ENV": "devnet", "TESSERA_REPORT_URL": "http://localhost:3000", "RELAYER_EVM_PRIVATE_KEY": key}), "indexer")
	require.NoError(t, err, "a devnet may report to a local website")
}

func TestMinFeeIsOptionalAndExact(t *testing.T) {
	c, err := Load(env(nil), "indexer")
	require.NoError(t, err)
	require.Nil(t, c.MinFee)
	c, err = Load(env(map[string]string{"TESSERA_MIN_FEE": "10000000000000000"}), "indexer")
	require.NoError(t, err)
	require.Equal(t, "10000000000000000", c.MinFee.String())
	for _, bad := range []string{"0.01", "-1", "1e16", "ten"} {
		_, err := Load(env(map[string]string{"TESSERA_MIN_FEE": bad}), "indexer")
		require.ErrorContains(t, err, "TESSERA_MIN_FEE", bad)
	}
}
