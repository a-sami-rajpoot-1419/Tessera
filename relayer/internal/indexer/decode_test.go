package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcutil/bech32"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/store"
	"github.com/tessera-bridge/tessera/internal/testdb"
)

// Contracts on the local Neutron devnet that produced testdata/neutron_txs.json.
const (
	devOutbox     = "neutron1hzz0s0ucrhdp6tue2lxk3c03nj6f60qy463we7lgx0wudd72ctmsw8xeng"
	devBridgeMint = "neutron19h0d6k4mtxw5qjr0aretjy9kwyem0hxclf88ka2uwjn47e90mqrqugwanh"
	devEthClient  = "neutron16sxavw8h0uqe565e5t7f9t72dxh8cr8d6ca8mq5xt9nn3djwy5ksrw3uag"
	devSigner     = "neutron1qegtv9h7xg5xr8us2m9yk5tqw0pjgx5gszg6dc"
)

func neutronAddr(t *testing.T, fill byte) string {
	t.Helper()
	b := make([]byte, 32)
	for i := range b {
		b[i] = fill
	}
	conv, err := bech32.ConvertBits(b, 8, 5, true)
	require.NoError(t, err)
	s, err := bech32.Encode("neutron", conv)
	require.NoError(t, err)
	return s
}

// deployment builds a manifest for the given chain IDs; the EVM addresses are fixed.
func deployment(t *testing.T, sepoliaChain uint64, neutronChain string, vault common.Address) *deployments.Deployment {
	t.Helper()
	d := &deployments.Deployment{Network: "test", Version: deployments.FormatVersion}
	d.Sepolia.ChainID = sepoliaChain
	d.Sepolia.Domain = deployments.Domain(fmt.Sprintf("eip155:%d", sepoliaChain))
	d.Sepolia.Contracts.Outbox = common.HexToAddress("0x00000000000000000000000000000000000000a1")
	d.Sepolia.Contracts.Inbox = common.HexToAddress("0x00000000000000000000000000000000000000a2")
	d.Sepolia.Contracts.TendermintLightClient = common.HexToAddress("0x00000000000000000000000000000000000000a3")
	d.Sepolia.Contracts.BondManager = common.HexToAddress("0x00000000000000000000000000000000000000a4")
	d.Sepolia.Contracts.BridgeVault = vault
	d.Sepolia.Contracts.TUSDC = common.HexToAddress("0x00000000000000000000000000000000000000a6")
	d.Neutron.ChainID = neutronChain
	d.Neutron.Domain = deployments.Domain("cosmos:" + neutronChain)
	d.Neutron.StartHeight = 1
	d.Neutron.Chain.Bech32Prefix = "neutron"
	d.Neutron.Contracts.Outbox = devOutbox
	d.Neutron.Contracts.Inbox = neutronAddr(t, 0x11)
	d.Neutron.Contracts.EthLightClient = devEthClient
	d.Neutron.Contracts.BridgeMint = devBridgeMint
	return d
}

func devnetDeployment(t *testing.T) *deployments.Deployment {
	return deployment(t, 31337, "tessera-local-1", common.HexToAddress("0x00000000000000000000000000000000000000a5"))
}

// testStore migrates a disposable database and returns a store with the relayer's privileges.
func testStore(t *testing.T) (*testdb.Env, *store.Store) {
	t.Helper()
	env := testdb.New(t)
	_, err := store.Migrate(context.Background(), env.Migrator)
	require.NoError(t, err)
	s, err := store.New(context.Background(), env.Open(t, "tessera_relayer"))
	require.NoError(t, err)
	return env, s
}

func applyAll(t *testing.T, s *store.Store, ops []op) error {
	t.Helper()
	return s.InTx(context.Background(), func(w store.Writer) error {
		for _, o := range ops {
			if err := o.apply(context.Background(), w); err != nil {
				return fmt.Errorf("%s: %w", o.what, err)
			}
		}
		return nil
	})
}

type fixtureTx struct {
	Tx struct {
		Hash     string `json:"hash"`
		Height   string `json:"height"`
		Index    uint32 `json:"index"`
		TxResult struct {
			Code   uint32         `json:"code"`
			Events []cosmos.Event `json:"events"`
		} `json:"tx_result"`
	} `json:"tx"`
	BlockTime time.Time `json:"block_time"`
}

// neutronFixtures loads real devnet transactions (testdata/neutron_txs.json).
func neutronFixtures(t *testing.T) (map[string]cosmos.Tx, map[int64]time.Time) {
	t.Helper()
	raw, err := os.ReadFile("testdata/neutron_txs.json")
	require.NoError(t, err)
	var f struct {
		Txs map[string]fixtureTx `json:"txs"`
	}
	require.NoError(t, json.Unmarshal(raw, &f))
	txs, times := map[string]cosmos.Tx{}, map[int64]time.Time{}
	for name, ft := range f.Txs {
		h, err := hex.DecodeString(ft.Tx.Hash)
		require.NoError(t, err)
		height, err := strconv.ParseInt(ft.Tx.Height, 10, 64)
		require.NoError(t, err)
		tx := cosmos.Tx{Height: height, Index: ft.Tx.Index, Code: ft.Tx.TxResult.Code, Events: ft.Tx.TxResult.Events}
		copy(tx.Hash[:], h)
		txs[name] = tx
		times[height] = ft.BlockTime.UTC()
	}
	return txs, times
}

func fixedTimes(times map[int64]time.Time) func(int64) (time.Time, error) {
	return func(h int64) (time.Time, error) {
		t, ok := times[h]
		if !ok {
			return time.Time{}, fmt.Errorf("no block time for %d", h)
		}
		return t, nil
	}
}

func TestDecodeRealNeutronTransactions(t *testing.T) {
	env, s := testStore(t)
	ctx := context.Background()
	txs, times := neutronFixtures(t)
	d, err := newNeutronDecoder(devnetDeployment(t))
	require.NoError(t, err)

	ops, err := d.decode([]cosmos.Tx{txs["sent_and_burned"], txs["update"], txs["prove_execution_header"]}, fixedTimes(times))
	require.NoError(t, err)
	require.Len(t, ops, 3)
	require.NoError(t, applyAll(t, s, ops))
	require.NoError(t, applyAll(t, s, ops), "indexing the same transactions again is a no-op")

	signer, err := d.dep.Neutron.Account(devSigner)
	require.NoError(t, err)
	var src, dst, sender, amount, fee, stage string
	require.NoError(t, env.Super.QueryRow(ctx, `select src_chain, dst_chain, sender, amount, fee, stage
		from public.messages`).Scan(&src, &dst, &sender, &amount, &fee, &stage))
	require.Equal(t, []string{"neutron", "sepolia", "0x" + hex.EncodeToString(signer), "200000000000000000000", "2000000000000000000", "sent"},
		[]string{src, dst, sender, amount, fee, stage})

	var slot int64
	var participants int16
	var submitter string
	require.NoError(t, env.Super.QueryRow(ctx, "select finalized_slot, participants, submitter from public.eth_updates").
		Scan(&slot, &participants, &submitter))
	require.Equal(t, int64(11837440), slot)
	require.Equal(t, int16(485), participants)
	require.Len(t, submitter, 42, "the signer is a 20-byte account")

	var number int64
	var root string
	require.NoError(t, env.Super.QueryRow(ctx, "select block_number, state_root from public.eth_execution_headers").Scan(&number, &root))
	require.Equal(t, int64(12384900), number)
	require.Equal(t, "0xa74b78a971a135292a559557646bc92b4b8361bba6aacd07e5583cda43f88707", root)
}

func TestNeutronDecoderTrustsOnlyTheDeploymentsContracts(t *testing.T) {
	txs, times := neutronFixtures(t)
	d, err := newNeutronDecoder(devnetDeployment(t))
	require.NoError(t, err)
	tx := txs["sent_and_burned"]

	// The same event type from any other contract is ignored.
	var spoofed []cosmos.Event
	for _, e := range tx.Events {
		if e.Type == evSent {
			c := cosmos.Event{Type: e.Type}
			for _, a := range e.Attributes {
				if a.Key == attrAddr {
					a.Value = neutronAddr(t, 0x22)
				}
				c.Attributes = append(c.Attributes, a)
			}
			spoofed = append(spoofed, c)
		}
	}
	require.NotEmpty(t, spoofed)
	forged := tx
	forged.Events = append(append([]cosmos.Event(nil), tx.Events...), spoofed...)
	ops, err := d.decode([]cosmos.Tx{forged}, fixedTimes(times))
	require.NoError(t, err)
	require.Len(t, ops, 1)

	// A send whose fields do not hash to its id is refused, not stored.
	tampered := tx
	tampered.Events = nil
	for _, e := range tx.Events {
		c := cosmos.Event{Type: e.Type}
		for _, a := range e.Attributes {
			if e.Type == evSent && a.Key == "nonce" {
				a.Value = "7"
			}
			c.Attributes = append(c.Attributes, a)
		}
		tampered.Events = append(tampered.Events, c)
	}
	_, err = d.decode([]cosmos.Tx{tampered}, fixedTimes(times))
	require.ErrorContains(t, err, "does not match")

	// A deployment for another chain refuses this chain's messages.
	other, err := newNeutronDecoder(deployment(t, 31337, "pion-1", common.Address{}))
	require.NoError(t, err)
	_, err = other.decode([]cosmos.Tx{tx}, fixedTimes(times))
	require.ErrorContains(t, err, "not Neutron → Sepolia of this deployment")
}

// sepoliaLogs builds logs with the contracts' generated ABIs, so topics and data are
// laid out exactly as the deployed contracts emit them.
type logBuilder struct {
	t     *testing.T
	dep   *deployments.Deployment
	index uint
}

func (b *logBuilder) log(contract string, addr common.Address, event string, block uint64, indexed []common.Hash, data ...any) types.Log {
	b.t.Helper()
	a, err := loadABI(contract)
	require.NoError(b.t, err)
	ev, ok := a.Events[event]
	require.True(b.t, ok, event)
	packed, err := ev.Inputs.NonIndexed().Pack(data...)
	require.NoError(b.t, err)
	b.index++
	return types.Log{Address: addr, Topics: append([]common.Hash{ev.ID}, indexed...), Data: packed,
		BlockNumber: block, TxHash: common.BigToHash(big.NewInt(int64(block))), Index: b.index}
}

func addrTopic(a common.Address) common.Hash { return common.BytesToHash(a.Bytes()) }
func uintTopic(n uint64) common.Hash         { return common.BigToHash(new(big.Int).SetUint64(n)) }

var sepoliaT0 = time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)

func blockTimes(n uint64) (time.Time, error) {
	return sepoliaT0.Add(time.Duration(n) * 12 * time.Second), nil
}

func TestDecodeSepoliaEvents(t *testing.T) {
	env, s := testStore(t)
	ctx := context.Background()
	v := loadVectors(t)
	out, outID := vectorMessage(t, v, "sepolia_to_neutron")
	_, inID := vectorMessage(t, v, "neutron_to_sepolia")
	vault := common.BytesToAddress(out.SrcApp[12:])
	dep := deployment(t, 11155111, "pion-1", vault)
	c := dep.Sepolia.Contracts
	d, err := newSepoliaDecoder(dep)
	require.NoError(t, err)
	b := &logBuilder{t: t, dep: dep}

	user := common.HexToAddress("0x00000000000000000000000000000000000000f1")
	relayer := common.HexToAddress("0x00000000000000000000000000000000000000f2")
	challenger := common.HexToAddress("0x00000000000000000000000000000000000000f3")
	transfer, err := DecodeTransfer(out.Payload)
	require.NoError(t, err)
	pid := common.HexToHash("0x01")
	logs := []types.Log{
		b.log("BondManager", c.BondManager, "Deposited", 5, []common.Hash{addrTopic(relayer)}, big.NewInt(1e16)),
		b.log("BridgeVault", c.BridgeVault, "Locked", 6, []common.Hash{outID, addrTopic(user)}, transfer.Amount, transfer.Fee),
		b.log("TesseraOutbox", c.Outbox, "MessageSent", 6, []common.Hash{outID}, messageTuple(out)),
		b.log("TesseraOutbox", c.Outbox, "OwnershipTransferred", 6, []common.Hash{addrTopic(user), addrTopic(relayer)}),
		b.log("TendermintLightClient", c.TendermintLightClient, "HeaderSubmitted", 10,
			[]common.Hash{pid, uintTopic(51), addrTopic(relayer)}, uint64(50), common.HexToHash("0xaa"), common.HexToHash("0xbb"),
			uint64(sepoliaT0.Add(10*12*time.Second+time.Minute).Unix())),
		b.log("TendermintLightClient", c.TendermintLightClient, "HeaderRejected", 11,
			[]common.Hash{pid, addrTopic(challenger)}, big.NewInt(3)),
		b.log("BondManager", c.BondManager, "Slashed", 11, []common.Hash{addrTopic(relayer), addrTopic(challenger)},
			big.NewInt(5e15), big.NewInt(5e15)),
		b.log("TesseraInbox", c.Inbox, "MessageExecuted", 12, []common.Hash{inID, addrTopic(relayer)}),
		b.log("TendermintLightClient", c.TendermintLightClient, "Frozen", 13, []common.Hash{addrTopic(user)}),
		b.log("TendermintLightClient", c.TendermintLightClient, "Recovered", 14, []common.Hash{uintTopic(60)}, common.HexToHash("0xcc")),
	}
	ops, err := d.decode(logs, blockTimes)
	require.NoError(t, err)
	require.Len(t, ops, 7, "ownership and freeze events are not indexed; the vault's Locked only supplies the sender")
	require.NoError(t, applyAll(t, s, ops))
	require.NoError(t, applyAll(t, s, ops), "indexing the same logs again is a no-op")

	var sender, recipient, amount, stage string
	require.NoError(t, env.Super.QueryRow(ctx, "select sender, recipient, amount, stage from public.messages where id = $1",
		common.Hash(outID).Hex()).Scan(&sender, &recipient, &amount, &stage))
	require.Equal(t, hex.EncodeToString(user.Bytes()), sender[2:])
	require.Equal(t, "0x"+hex.EncodeToString(transfer.Recipient), recipient)
	require.Equal(t, transfer.Amount.String(), amount)
	require.Equal(t, "sent", stage)

	var status, chal string
	var idx int32
	require.NoError(t, env.Super.QueryRow(ctx, "select status, challenger, challenged_index from public.tm_headers").Scan(&status, &chal, &idx))
	require.Equal(t, []any{"rejected", "0x" + hex.EncodeToString(challenger.Bytes()), int32(3)}, []any{status, chal, idx})

	var recBlock, recHeight int64
	var recIndex int32
	var recHash []byte
	require.NoError(t, env.Super.QueryRow(ctx, "select block, log_index, height, app_hash from tessera.tm_recoveries").
		Scan(&recBlock, &recIndex, &recHeight, &recHash))
	require.Equal(t, []any{int64(14), int32(10), int64(60), common.HexToHash("0xcc").Bytes()}, []any{recBlock, recIndex, recHeight, recHash})

	var kinds []string
	require.NoError(t, env.Super.QueryRow(ctx, "select array_agg(kind order by block) from public.bond_events").Scan(&kinds))
	require.Equal(t, []string{"deposited", "slashed"}, kinds)
	var executions int
	require.NoError(t, env.Super.QueryRow(ctx, "select count(*) from tessera.message_executions where id = $1", inID[:]).Scan(&executions))
	require.Equal(t, 1, executions, "an execution is stored before its send is indexed")

	// A log from a deployment contract with an event its ABI does not know is an error.
	unknown := logs[0]
	unknown.Topics = []common.Hash{common.HexToHash("0xdead")}
	_, err = d.decode([]types.Log{unknown}, blockTimes)
	require.ErrorContains(t, err, "unknown event")

	// A message that does not hash to its id is refused.
	bad := out
	bad.Nonce++
	_, err = d.decode([]types.Log{b.log("TesseraOutbox", c.Outbox, "MessageSent", 6, []common.Hash{outID}, messageTuple(bad))}, blockTimes)
	require.ErrorContains(t, err, "does not match")
}
