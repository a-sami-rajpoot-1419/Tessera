package indexer

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/deployments"
	"github.com/tessera-bridge/tessera/internal/store"
)

// Event types and attributes emitted by the Neutron contracts.
const (
	evSent     = "wasm-tessera_message_sent"     // outbox
	evExecuted = "wasm-tessera_message_executed" // inbox
	evBurned   = "wasm-tessera_tusdc_burned"     // bridge-mint
	evWasm     = "wasm"                          // response attributes (eth-light-client)
	evMessage  = "message"                       // SDK: the signer of each message
	attrAddr   = "_contract_address"
	attrMsgIdx = "msg_index"
)

type neutronDecoder struct {
	dep                                  *deployments.Deployment
	outbox, inbox, ethClient, bridgeMint string
	mintApp                              [32]byte
}

func newNeutronDecoder(dep *deployments.Deployment) (*neutronDecoder, error) {
	c := dep.Neutron.Contracts
	mint, err := dep.Neutron.Contract(c.BridgeMint)
	if err != nil {
		return nil, err
	}
	d := &neutronDecoder{dep: dep, outbox: c.Outbox, inbox: c.Inbox, ethClient: c.EthLightClient, bridgeMint: c.BridgeMint}
	copy(d.mintApp[:], mint)
	return d, nil
}

func (d *neutronDecoder) contracts() []string {
	return []string{d.outbox, d.inbox, d.ethClient, d.bridgeMint}
}

// decode returns the writes for txs (in chain order). Only events whose
// _contract_address is one of the deployment's contracts count: anyone can emit an
// event with the same type from another contract.
func (d *neutronDecoder) decode(txs []cosmos.Tx, blockTime func(int64) (time.Time, error)) (ops []op, err error) {
	defer recoverDecode(&err)
	for _, tx := range txs {
		if tx.Height <= 0 {
			return nil, fmt.Errorf("tx %x has height %d", tx.Hash, tx.Height)
		}
		bt, err := blockTime(tx.Height)
		if err != nil {
			return nil, err
		}
		block := uint64(tx.Height)
		hash := store.Hash(tx.Hash)
		at := fmt.Sprintf("neutron tx %X", tx.Hash[:])
		for i, e := range tx.Events {
			addr, _ := e.Get(attrAddr)
			switch {
			case e.Type == evSent && addr == d.outbox:
				o, err := d.messageSent(tx, e, hash, block, bt)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", at, err)
				}
				ops = append(ops, o)
			case e.Type == evExecuted && addr == d.inbox:
				id, err := hash32(e, "id")
				if err != nil {
					return nil, fmt.Errorf("%s: %w", at, err)
				}
				exec, err := d.account(e, "executor")
				if err != nil {
					return nil, fmt.Errorf("%s: %w", at, err)
				}
				rec := store.MessageExecuted{ID: id, Chain: store.Neutron, Tx: hash, Block: block, BlockTime: bt, Executor: exec}
				ops = append(ops, op{at + " executed", func(ctx context.Context, w store.Writer) error {
					_, err := w.RecordMessageExecuted(ctx, rec)
					return err
				}})
			case e.Type == evWasm && addr == d.ethClient:
				o, err := d.lightClient(tx, i, e, hash, block, bt)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", at, err)
				}
				if o != nil {
					o.what = at + " eth-light-client"
					ops = append(ops, *o)
				}
			}
		}
	}
	return ops, nil
}

func (d *neutronDecoder) messageSent(tx cosmos.Tx, e cosmos.Event, hash store.Hash, block uint64, bt time.Time) (op, error) {
	id, err := hash32(e, "id")
	if err != nil {
		return op{}, err
	}
	var m Message
	version, err := uintAttr(e, "version", 8)
	if err != nil {
		return op{}, err
	}
	m.Version = uint8(version)
	if m.Nonce, err = uintAttr(e, "nonce", 64); err != nil {
		return op{}, err
	}
	for key, dst := range map[string]*[32]byte{"src_domain": &m.SrcDomain, "src_app": &m.SrcApp, "dst_domain": &m.DstDomain, "dst_app": &m.DstApp} {
		if *dst, err = hash32(e, key); err != nil {
			return op{}, err
		}
	}
	raw, _ := e.Get("payload")
	if m.Payload, err = hex.DecodeString(raw); err != nil {
		return op{}, fmt.Errorf("payload: %w", err)
	}
	if err := m.check(id); err != nil {
		return op{}, err
	}
	if m.SrcDomain != d.dep.Neutron.Domain || m.DstDomain != d.dep.Sepolia.Domain {
		return op{}, fmt.Errorf("message %x routes %x → %x, not Neutron → Sepolia of this deployment", id, m.SrcDomain, m.DstDomain)
	}
	rec := store.MessageSent{ID: id, SrcChain: store.Neutron, DstChain: store.Sepolia, SrcApp: m.SrcApp,
		DstApp: m.DstApp, Nonce: m.Nonce, Payload: m.Payload, Tx: hash, Block: block, BlockTime: bt}
	if m.SrcApp == d.mintApp {
		t, err := DecodeTransfer(m.Payload)
		if err != nil {
			return op{}, fmt.Errorf("tUSDC message %x: %w", id, err)
		}
		sender, err := d.burnSender(tx, e)
		if err != nil {
			return op{}, err
		}
		rec.Transfer = &store.Transfer{Sender: sender, Recipient: t.Recipient, Amount: t.Amount, Fee: t.Fee}
	}
	return op{fmt.Sprintf("neutron height %d sent %x", block, id), func(ctx context.Context, w store.Writer) error {
		_, err := w.RecordMessageSent(ctx, rec)
		return err
	}}, nil
}

// burnSender finds the bridge-mint burn that produced a send: the one burned event in
// the same message of the transaction. With none or several, the sender is left unknown
// rather than guessed.
func (d *neutronDecoder) burnSender(tx cosmos.Tx, sent cosmos.Event) ([]byte, error) {
	idx, _ := sent.Get(attrMsgIdx)
	var found []cosmos.Event
	for _, e := range tx.Events {
		if addr, _ := e.Get(attrAddr); e.Type == evBurned && addr == d.bridgeMint {
			if i, _ := e.Get(attrMsgIdx); i == idx {
				found = append(found, e)
			}
		}
	}
	if len(found) != 1 {
		return nil, nil
	}
	return d.account(found[0], "sender")
}

func (d *neutronDecoder) lightClient(tx cosmos.Tx, index int, e cosmos.Event, hash store.Hash, block uint64, bt time.Time) (*op, error) {
	action, _ := e.Get("action")
	switch action {
	case "update":
		slot, err := uintAttr(e, "finalized_slot", 63)
		if err != nil {
			return nil, err
		}
		participants, err := uintAttr(e, "participants", 15)
		if err != nil {
			return nil, err
		}
		rotatedRaw, _ := e.Get("rotated")
		rotated, err := strconv.ParseBool(rotatedRaw)
		if err != nil {
			return nil, fmt.Errorf("rotated: %w", err)
		}
		signer, err := d.signer(tx, e)
		if err != nil {
			return nil, err
		}
		u := store.EthUpdate{Tx: hash, EventIndex: int32(index), Block: block, BlockTime: bt, // #nosec G115 -- events per tx
			FinalizedSlot: slot, Participants: int16(participants), Rotated: rotated, Submitter: signer}
		return &op{apply: func(ctx context.Context, w store.Writer) error {
			_, err := w.RecordEthUpdate(ctx, u)
			return err
		}}, nil
	case "prove_execution_header":
		if _, already := e.Get("already_proven"); already {
			return nil, nil // the block was proven earlier; that event is indexed
		}
		number, err := uintAttr(e, "block_number", 63)
		if err != nil {
			return nil, err
		}
		root, err := hash32(e, "state_root")
		if err != nil {
			return nil, err
		}
		x := store.ExecutionHeader{BlockNumber: number, StateRoot: root, Tx: hash, Block: block, BlockTime: bt}
		return &op{apply: func(ctx context.Context, w store.Writer) error {
			_, err := w.RecordExecutionHeader(ctx, x)
			return err
		}}, nil
	}
	return nil, nil // instantiate, add_fork, ownership: not indexed
}

// signer is the account that sent the message containing e: the SDK's "message" event
// with the same msg_index carries it.
func (d *neutronDecoder) signer(tx cosmos.Tx, e cosmos.Event) ([]byte, error) {
	idx, ok := e.Get(attrMsgIdx)
	if !ok {
		return nil, fmt.Errorf("event %s has no %s", e.Type, attrMsgIdx)
	}
	for _, m := range tx.Events {
		if m.Type != evMessage {
			continue
		}
		if i, _ := m.Get(attrMsgIdx); i != idx {
			continue
		}
		if _, ok := m.Get("sender"); ok {
			return d.account(m, "sender")
		}
	}
	return nil, fmt.Errorf("no signer for message %s", idx)
}

func hash32(e cosmos.Event, key string) ([32]byte, error) {
	var out [32]byte
	v, ok := e.Get(key)
	if !ok {
		return out, fmt.Errorf("%s: missing %s", e.Type, key)
	}
	b, err := hex.DecodeString(v)
	if err != nil || len(b) != 32 {
		return out, fmt.Errorf("%s: %s is not 32 hex bytes", e.Type, key)
	}
	copy(out[:], b)
	return out, nil
}

func (d *neutronDecoder) account(e cosmos.Event, key string) ([]byte, error) {
	v, ok := e.Get(key)
	if !ok {
		return nil, fmt.Errorf("%s: missing %s", e.Type, key)
	}
	b, err := d.dep.Neutron.Account(v)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", e.Type, key, err)
	}
	return b, nil
}

func uintAttr(e cosmos.Event, key string, bits int) (uint64, error) {
	v, ok := e.Get(key)
	if !ok {
		return 0, fmt.Errorf("%s: missing %s", e.Type, key)
	}
	n, err := strconv.ParseUint(v, 10, bits)
	if err != nil {
		return 0, fmt.Errorf("%s: %s: %w", e.Type, key, err)
	}
	return n, nil
}

// recoverDecode turns a panic in decoding (an ABI value of an unexpected type) into an
// error, so one malformed event stops the batch instead of the process.
func recoverDecode(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("decode: %v", r)
	}
}
