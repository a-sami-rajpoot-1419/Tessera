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
		"":                 "--roles is empty",
		"indexer,indexer":  "listed twice",
		"admin":            "unknown role",
		"indexer,executor": "not implemented",
	} {
		_, err := ParseRoles(in)
		require.ErrorContains(t, err, want, in)
	}
}
