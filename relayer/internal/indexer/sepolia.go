package indexer

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/store"
)

func loadABI(name string) (abi.ABI, error) { return contracts.ABI(name) }

// op is one store write, applied in chain order inside a batch's transaction.
type op struct {
	what  string
	apply func(ctx context.Context, w store.Writer) error
}

// sepoliaDecoder turns logs of the deployment's Sepolia contracts into store writes.
type sepoliaDecoder struct {
	dep       *deployments.Deployment
	contracts map[common.Address]abi.ABI
	vault     [32]byte
}

func newSepoliaDecoder(dep *deployments.Deployment) (*sepoliaDecoder, error) {
	c := dep.Sepolia.Contracts
	d := &sepoliaDecoder{dep: dep, contracts: map[common.Address]abi.ABI{}, vault: deployments.EVMApp(c.BridgeVault)}
	for name, addr := range map[string]common.Address{
		"TesseraOutbox": c.Outbox, "TesseraInbox": c.Inbox, "TendermintLightClient": c.TendermintLightClient,
		"BondManager": c.BondManager, "BridgeVault": c.BridgeVault,
	} {
		a, err := loadABI(name)
		if err != nil {
			return nil, fmt.Errorf("load %s abi: %w", name, err)
		}
		d.contracts[addr] = a
	}
	return d, nil
}

func (d *sepoliaDecoder) addresses() []common.Address {
	out := make([]common.Address, 0, len(d.contracts))
	for a := range d.contracts {
		out = append(out, a)
	}
	return out
}

// messageTuple mirrors the Message struct in MessageSent; abi.ConvertType needs the
// same field names and types as the decoder's generated struct.
type messageTuple struct {
	Version   uint8    `json:"version"`
	SrcDomain [32]byte `json:"srcDomain"`
	SrcApp    [32]byte `json:"srcApp"`
	Nonce     uint64   `json:"nonce"`
	DstDomain [32]byte `json:"dstDomain"`
	DstApp    [32]byte `json:"dstApp"`
	Payload   []byte   `json:"payload"`
}

var bondKinds = map[string]string{
	"Deposited": store.BondDeposited, "WithdrawalRequested": store.BondWithdrawalRequested,
	"WithdrawalCancelled": store.BondWithdrawalCancelled, "Withdrawn": store.BondWithdrawn,
	"Locked": store.BondLocked, "Unlocked": store.BondUnlocked, "Slashed": store.BondSlashed,
}

// decode returns the writes for logs (in chain order). blockTime looks up a block's
// timestamp. Events the index does not track (ownership, pause, rate limit) are skipped.
func (d *sepoliaDecoder) decode(logs []types.Log, blockTime func(uint64) (time.Time, error)) (ops []op, err error) {
	defer recoverDecode(&err)
	// The vault's Locked event names the sender of a transfer; MessageSent does not.
	senders := map[[32]byte][]byte{}
	for _, l := range logs {
		if l.Address != d.dep.Sepolia.Contracts.BridgeVault {
			continue
		}
		ev, fields, err := d.unpack(l)
		if err != nil {
			return nil, err
		}
		if ev == "Locked" {
			senders[fields["id"].([32]byte)] = fields["sender"].(common.Address).Bytes()
		}
	}

	for _, l := range logs {
		ev, f, err := d.unpack(l)
		if err != nil {
			return nil, err
		}
		if ev == "" {
			continue
		}
		bt, err := blockTime(l.BlockNumber)
		if err != nil {
			return nil, err
		}
		tx := store.Hash(l.TxHash)
		at := fmt.Sprintf("sepolia block %d log %d", l.BlockNumber, l.Index)
		switch addr := l.Address; {
		case addr == d.dep.Sepolia.Contracts.Outbox && ev == "MessageSent":
			var m messageTuple
			m = *abi.ConvertType(f["message"], &m).(*messageTuple)
			o, err := d.messageSent(f["id"].([32]byte), Message(m), senders, tx, l.BlockNumber, bt)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", at, err)
			}
			ops = append(ops, o)
		case addr == d.dep.Sepolia.Contracts.Inbox && ev == "MessageExecuted":
			e := store.MessageExecuted{ID: f["id"].([32]byte), Chain: store.Sepolia, Tx: tx, Block: l.BlockNumber,
				BlockTime: bt, Executor: f["executor"].(common.Address).Bytes()}
			ops = append(ops, op{at + " MessageExecuted", func(ctx context.Context, w store.Writer) error {
				_, err := w.RecordMessageExecuted(ctx, e)
				return err
			}})
		case addr == d.dep.Sepolia.Contracts.TendermintLightClient:
			o, err := d.header(ev, f, tx, l.BlockNumber, l.Index, bt)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", at, err)
			}
			if o != nil {
				o.what = at + " " + ev
				ops = append(ops, *o)
			}
		case addr == d.dep.Sepolia.Contracts.BondManager:
			kind, ok := bondKinds[ev]
			if !ok {
				continue
			}
			b := store.BondEvent{Tx: tx, LogIndex: int32(l.Index), Block: l.BlockNumber, BlockTime: bt, // #nosec G115 -- log index in a block
				Relayer: f["relayer"].(common.Address).Bytes(), Kind: kind}
			if kind == store.BondSlashed {
				b.Amount, b.Burned = f["reward"].(*big.Int), f["burned"].(*big.Int)
				b.Challenger = f["challenger"].(common.Address).Bytes()
			} else {
				b.Amount = f["amount"].(*big.Int)
			}
			ops = append(ops, op{at + " " + ev, func(ctx context.Context, w store.Writer) error {
				_, err := w.RecordBondEvent(ctx, b)
				return err
			}})
		}
	}
	return ops, nil
}

func (d *sepoliaDecoder) messageSent(id [32]byte, m Message, senders map[[32]byte][]byte,
	tx store.Hash, block uint64, bt time.Time) (op, error) {
	if err := m.check(id); err != nil {
		return op{}, err
	}
	if m.SrcDomain != d.dep.Sepolia.Domain || m.DstDomain != d.dep.Neutron.Domain {
		return op{}, fmt.Errorf("message %x routes %x → %x, not Sepolia → Neutron of this deployment", id, m.SrcDomain, m.DstDomain)
	}
	rec := store.MessageSent{ID: id, SrcChain: store.Sepolia, DstChain: store.Neutron, SrcApp: m.SrcApp,
		DstApp: m.DstApp, Nonce: m.Nonce, Payload: m.Payload, Tx: tx, Block: block, BlockTime: bt}
	if m.SrcApp == d.vault {
		t, err := DecodeTransfer(m.Payload)
		if err != nil {
			return op{}, fmt.Errorf("tUSDC message %x: %w", id, err)
		}
		rec.Transfer = &store.Transfer{Sender: senders[id], Recipient: t.Recipient, Amount: t.Amount, Fee: t.Fee}
	}
	return op{fmt.Sprintf("sepolia block %d MessageSent %x", block, id), func(ctx context.Context, w store.Writer) error {
		_, err := w.RecordMessageSent(ctx, rec)
		return err
	}}, nil
}

func (d *sepoliaDecoder) header(ev string, f map[string]any, tx store.Hash, block uint64, index uint, bt time.Time) (*op, error) {
	pid, _ := f["pendingId"].([32]byte)
	resolve := func(status string, challenger []byte, index *int32) *op {
		r := store.HeaderResolved{PendingID: pid, Status: status, Challenger: challenger, ChallengedIndex: index,
			Tx: tx, Block: block, BlockTime: bt}
		return &op{apply: func(ctx context.Context, w store.Writer) error {
			_, err := w.RecordHeaderResolved(ctx, r)
			return err
		}}
	}
	switch ev {
	case "HeaderSubmitted":
		deadline := f["deadline"].(uint64)
		if deadline > math.MaxInt64 {
			return nil, fmt.Errorf("deadline %d out of range", deadline)
		}
		s := store.HeaderSubmitted{PendingID: pid, Height: f["height"].(uint64), TrustedHeight: f["trustedHeight"].(uint64),
			Submitter: f["submitter"].(common.Address).Bytes(), HeaderHash: f["headerHash"].([32]byte),
			AppHash: f["appHash"].([32]byte), Deadline: time.Unix(int64(deadline), 0).UTC(), Tx: tx, Block: block, BlockTime: bt}
		return &op{apply: func(ctx context.Context, w store.Writer) error {
			_, err := w.RecordHeaderSubmitted(ctx, s)
			return err
		}}, nil
	case "Recovered":
		r := store.ClientRecovered{Tx: tx, LogIndex: int32(index), Block: block, BlockTime: bt, // #nosec G115 -- log index in a block
			Height: f["height"].(uint64), AppHash: f["appHash"].([32]byte)}
		return &op{apply: func(ctx context.Context, w store.Writer) error {
			_, err := w.RecordClientRecovered(ctx, r)
			return err
		}}, nil
	case "HeaderFinalized":
		return resolve(store.HeaderFinalized, nil, nil), nil
	case "HeaderDiscarded":
		return resolve(store.HeaderDiscarded, nil, nil), nil
	case "Misbehaviour":
		return resolve(store.HeaderMisbehaviour, nil, nil), nil
	case "HeaderRejected":
		idx := f["index"].(*big.Int)
		if !idx.IsInt64() || idx.Int64() > math.MaxInt32 {
			return nil, fmt.Errorf("challenged index %s out of range", idx)
		}
		i := int32(idx.Int64())
		return resolve(store.HeaderRejected, f["challenger"].(common.Address).Bytes(), &i), nil
	}
	return nil, nil // Frozen, GuardianSet, ownership: not indexed
}

// unpack decodes a log of one of the deployment's contracts into its event name and
// fields (indexed and not). An event not in the contract's ABI is an error: the
// deployment and this binary disagree about the contract.
func (d *sepoliaDecoder) unpack(l types.Log) (string, map[string]any, error) {
	contract, ok := d.contracts[l.Address]
	if !ok || len(l.Topics) == 0 {
		return "", nil, nil
	}
	ev, err := contract.EventByID(l.Topics[0])
	if err != nil {
		return "", nil, fmt.Errorf("log %d of block %d from %s: unknown event %s", l.Index, l.BlockNumber, l.Address, l.Topics[0])
	}
	fields := map[string]any{}
	if err := ev.Inputs.NonIndexed().UnpackIntoMap(fields, l.Data); err != nil {
		return "", nil, fmt.Errorf("decode %s: %w", ev.Name, err)
	}
	var indexed abi.Arguments
	for _, in := range ev.Inputs {
		if in.Indexed {
			indexed = append(indexed, in)
		}
	}
	if err := abi.ParseTopicsIntoMap(fields, indexed, l.Topics[1:]); err != nil {
		return "", nil, fmt.Errorf("decode %s topics: %w", ev.Name, err)
	}
	return ev.Name, fields, nil
}
