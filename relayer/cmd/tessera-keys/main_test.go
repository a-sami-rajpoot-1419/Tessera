package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
)

func TestKeysArePrivateDistinctAndNeverReplaced(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	var out bytes.Buffer
	require.NoError(t, run(&out, dir, "../../../deployments", "testnet"))

	keyLine := regexp.MustCompile(`(?m)^[A-Z_]+PRIVATE_KEY=0x([0-9a-f]{64})$`)
	phraseLine := regexp.MustCompile(`(?m)^[A-Z_]+MNEMONIC="([a-z ]+)"$`)
	seen := map[string]bool{}
	for _, h := range holders {
		path := filepath.Join(dir, "testnet-"+h.name+".env")
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		b, err := os.ReadFile(path)
		require.NoError(t, err)

		m := keyLine.FindSubmatch(b)
		require.NotNil(t, m, h.name)
		key, err := crypto.HexToECDSA(string(m[1]))
		require.NoError(t, err)
		require.Contains(t, out.String(), crypto.PubkeyToAddress(key.PublicKey).Hex())
		secrets := []string{string(m[1])}
		if p := phraseLine.FindSubmatch(b); h.cosmoVar != "" {
			require.NotNil(t, p, h.name)
			require.Len(t, strings.Fields(string(p[1])), 24)
			secrets = append(secrets, string(p[1]))
		}
		for _, s := range secrets {
			require.False(t, seen[s], "a key is shared")
			seen[s] = true
			require.NotContains(t, out.String(), s, "a key was printed")
		}
	}
	require.Equal(t, 3, strings.Count(out.String(), "fetch1"))

	before, err := os.ReadFile(filepath.Join(dir, "testnet-deployer.env"))
	require.NoError(t, err)
	require.ErrorContains(t, run(&out, dir, "../../../deployments", "testnet"), "exists")
	after, err := os.ReadFile(filepath.Join(dir, "testnet-deployer.env"))
	require.NoError(t, err)
	require.Equal(t, before, after)
}
