package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/deployments"
)

const committed = "../../../deployments"

func writeConfig(t *testing.T, edit func(string) string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(committed, "config", "testnet.json"))
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "config"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config", "testnet.json"), []byte(edit(string(raw))), 0o600))
	return dir
}

func TestCommittedConfigsLoad(t *testing.T) {
	c, err := loadConfig(committed, "testnet")
	require.NoError(t, err)
	require.Equal(t, uint64(11155111), c.SepoliaChainID)
	// The creation fee must be covered by the balance the deployment insists on.
	require.Positive(t, c.MinDeployerFees.Cmp(&c.DenomCreationFee.Int))
	require.Positive(t, c.MinDeployerWei.Sign())
	_, err = loadConfig(committed, "rehearsal")
	require.NoError(t, err)
}

func TestConfigRefusesWhatWouldDeployABrokenBridge(t *testing.T) {
	for name, c := range map[string]struct{ old, new, want string }{
		"mainnet":          {`"sepolia_chain_id": 11155111`, `"sepolia_chain_id": 1`, "testnet chain ID"},
		"rounded amount":   {`"1000000000000000000"`, `1e18`, "decimal string"},
		"unknown field":    {`"network"`, `"extra": 1, "network"`, "unknown field"},
		"other network":    {`"network": "testnet"`, `"network": "other"`, `for "other"`},
		"no bond":          {`"min_bond_wei": "10000000000000000"`, `"min_bond_wei": "0"`, "must be positive"},
		"window too long":  {`"challenge_window_seconds": 60`, `"challenge_window_seconds": 1209600`, "shorter than the trusting period"},
		"bad gas price":    {`"gas_price": "1000000000"`, `"gas_price": "cheap"`, "decimal number"},
		"negative balance": {`"min_deployer_wei": "1`, `"min_deployer_wei": "-1`, "whole number"},
	} {
		dir := writeConfig(t, func(s string) string {
			require.Contains(t, s, c.old, name)
			return strings.Replace(s, c.old, c.new, 1)
		})
		_, err := loadConfig(dir, "testnet")
		require.ErrorContains(t, err, c.want, name)
	}
	_, err := loadConfig(committed, "../testnet")
	require.ErrorContains(t, err, "network name")
}

func TestRecordResumesAndRefusesOtherChains(t *testing.T) {
	c, err := loadConfig(committed, "testnet")
	require.NoError(t, err)
	dir := t.TempDir()
	r, err := openRecord(dir, c)
	require.NoError(t, err)
	r.Contracts["cosmos_outbox"] = "fetch1abc"
	r.Code["outbox"] = code{ID: 7, Checksum: "aa"}
	require.NoError(t, r.save())

	again, err := openRecord(dir, c)
	require.NoError(t, err)
	require.Equal(t, r.Contracts, again.Contracts)
	require.Equal(t, r.Code, again.Code)
	require.NoFileExists(t, r.path+".tmp")

	c.CosmosChainID = "another-1"
	_, err = openRecord(dir, c)
	require.ErrorContains(t, err, "other chains")
}

const hash1, hash2 = "0x1111111111111111111111111111111111111111111111111111111111111111", "0x2222222222222222222222222222222222222222222222222222222222222222"

func TestParseBroadcast(t *testing.T) {
	file := `{"transactions":[
	  {"hash":"` + hash1 + `","transactionType":"CREATE","contractName":"TUSDC","contractAddress":"0x00000000000000000000000000000000000000aa","function":null},
	  {"hash":"` + hash2 + `","transactionType":"CALL","contractName":"TesseraOutbox","contractAddress":"0x00000000000000000000000000000000000000bb","function":"setApp(address,bool)"}],
	 "receipts":[
	  {"transactionHash":"` + hash2 + `","status":"0x1","gasUsed":"0x20","blockNumber":"0x65"},
	  {"transactionHash":"` + hash1 + `","status":"0x1","gasUsed":"0x10","blockNumber":"0x64"}]}`
	b, err := parseBroadcast([]byte(file))
	require.NoError(t, err)
	require.Equal(t, map[string]common.Address{"TUSDC": common.HexToAddress("0xaa")}, b.created)
	require.Equal(t, uint64(100), b.firstBlock, "the indexer starts at the first block, whatever the receipt order")
	require.Equal(t, []step{
		{Name: "create TUSDC", Chain: "sepolia", Tx: hash1, Gas: 16},
		{Name: "TesseraOutbox.setApp", Chain: "sepolia", Tx: hash2, Gas: 32},
	}, b.steps)

	_, err = parseBroadcast([]byte(strings.Replace(file, `"status":"0x1"`, `"status":"0x0"`, 1)))
	require.ErrorContains(t, err, "failed")
	_, err = parseBroadcast([]byte(strings.Replace(file, `"transactionHash":"`+hash1, `"transactionHash":"0x33`+hash1[4:], 1)))
	require.ErrorContains(t, err, "no receipt")
}

func TestManifestNeedsEveryContract(t *testing.T) {
	c, err := loadConfig(committed, "rehearsal")
	require.NoError(t, err)
	r, err := openRecord(t.TempDir(), c)
	require.NoError(t, err)
	d := &deployer{cfg: c, rec: r}
	for i, name := range []string{"sepolia_outbox", "sepolia_inbox", "tendermint_light_client", "bond_manager", "bridge_vault", "tusdc"} {
		_, err := d.manifest()
		require.ErrorContains(t, err, "incomplete", name)
		r.Contracts[name] = common.BytesToAddress([]byte{byte(i + 1)}).Hex()
	}
	const contract = "neutron1hzz0s0ucrhdp6tue2lxk3c03nj6f60qy463we7lgx0wudd72ctmsw8xeng"
	for _, name := range []string{"cosmos_outbox", "cosmos_inbox", "eth_light_client", "bridge_mint"} {
		_, err := d.manifest()
		require.ErrorContains(t, err, "no "+name)
		r.Contracts[name] = contract
	}
	r.StartHeight = 9
	dep, err := d.manifest()
	require.NoError(t, err)
	require.Equal(t, deployments.Domain("cosmos:tessera-local-1"), dep.Neutron.Domain)
	require.Equal(t, c.Chain, dep.Neutron.Chain, "chain settings survive the round trip")
}
