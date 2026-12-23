package cosmwasm

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"

	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
)

// Balance is the signer's balance of denom (cosmos.bank.v1beta1.Query/Balance).
func (s *Signer) Balance(ctx context.Context, denom string) (*big.Int, error) {
	var req []byte
	req = appendField(req, 1, []byte(s.address))
	req = appendField(req, 2, []byte(denom))
	res, err := s.node.ABCIQuery(ctx, "/cosmos.bank.v1beta1.Query/Balance", req, 0, false)
	if err != nil {
		return nil, err
	}
	coin, err := field(res.Value, 1)
	if err != nil {
		return nil, fmt.Errorf("balance: %w", err)
	}
	amount, err := field(coin, 2)
	if err != nil {
		return nil, fmt.Errorf("balance: %w", err)
	}
	n, ok := new(big.Int).SetString(string(amount), 10)
	if !ok {
		return nil, errors.New("balance: amount is not a number")
	}
	return n, nil
}

// Store uploads a contract and returns its code ID, after checking that the chain stored
// exactly these bytes.
func (s *Signer) Store(ctx context.Context, wasm []byte) (codeID uint64, tx cosmos.Tx, err error) {
	var zipped bytes.Buffer // wasmd takes gzip, which costs less gas and fits more nodes' limits
	w := gzip.NewWriter(&zipped)
	if _, err := w.Write(wasm); err != nil {
		return 0, cosmos.Tx{}, err
	}
	if err := w.Close(); err != nil {
		return 0, cosmos.Tx{}, err
	}
	var msg []byte
	msg = appendField(msg, 1, []byte(s.address))
	msg = appendField(msg, 2, zipped.Bytes())
	if tx, err = s.submit(ctx, "/cosmwasm.wasm.v1.MsgStoreCode", msg); err != nil {
		return 0, tx, err
	}
	want := sha256.Sum256(wasm)
	if got, err := attribute(tx, "store_code", "code_checksum"); err != nil {
		return 0, tx, err
	} else if got != hex.EncodeToString(want[:]) {
		return 0, tx, fmt.Errorf("the chain stored code %s, expected %x", got, want)
	}
	id, err := attribute(tx, "store_code", "code_id")
	if err != nil {
		return 0, tx, err
	}
	codeID, err = strconv.ParseUint(id, 10, 64)
	return codeID, tx, err
}

// Instantiate creates a contract with no admin, so its code can never be replaced, and
// returns its address. funds (of the fee denom, may be nil) are sent to the contract.
func (s *Signer) Instantiate(ctx context.Context, codeID uint64, label string, msg []byte, funds *big.Int) (string, cosmos.Tx, error) {
	var m []byte
	m = appendField(m, 1, []byte(s.address))
	m = appendVarintField(m, 3, codeID)
	m = appendField(m, 4, []byte(label))
	m = appendField(m, 5, msg)
	if funds != nil && funds.Sign() > 0 {
		var coin []byte
		coin = appendField(coin, 1, []byte(s.chain.FeeDenom))
		coin = appendField(coin, 2, []byte(funds.String()))
		m = appendField(m, 6, coin)
	}
	tx, err := s.submit(ctx, "/cosmwasm.wasm.v1.MsgInstantiateContract", m)
	if err != nil {
		return "", tx, err
	}
	addr, err := attribute(tx, "instantiate", "_contract_address")
	return addr, tx, err
}

func attribute(tx cosmos.Tx, event, key string) (string, error) {
	for _, e := range tx.Events {
		if v, ok := e.Get(key); ok && e.Type == event {
			return v, nil
		}
	}
	return "", fmt.Errorf("tx %X has no %s.%s", tx.Hash, event, key)
}
