package evm

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/tessera-bridge/tessera/internal/chains/retry"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

const (
	// gasMarginNum/Den pads the estimate: state can change between estimate and inclusion.
	gasMarginNum, gasMarginDen = 12, 10
	// receiptTimeout bounds waiting for a sent transaction to be mined.
	receiptTimeout = 3 * time.Minute
)

// Call runs a view function at the latest block and returns its outputs. A revert with a
// custom error of the contract comes back as *contracts.RevertError.
func (c *Client) Call(ctx context.Context, to common.Address, a abi.ABI, method string, args ...any) ([]any, error) {
	data, err := a.Pack(method, args...)
	if err != nil {
		return nil, fmt.Errorf("pack %s: %w", method, err)
	}
	var out []byte
	err = retry.Do(ctx, c.policy, "sepolia call "+method, func(ctx context.Context) error {
		var err error
		out, err = c.eth.CallContract(ctx, ethereum.CallMsg{To: &to, Data: data}, nil)
		if r := revertOf(a, err); r != nil {
			return retry.Permanent(r)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	vals, err := a.Unpack(method, out)
	if err != nil {
		return nil, fmt.Errorf("unpack %s: %w", method, err)
	}
	return vals, nil
}

// Sender signs and sends transactions from one key. Its sends are serialized, so nonces
// never collide within the process; run one process per key.
type Sender struct {
	c    *Client
	key  *ecdsa.PrivateKey
	from common.Address
	mu   sync.Mutex
}

// NewSender loads a hex private key (with or without 0x). The key is never logged.
func (c *Client) NewSender(keyHex string) (*Sender, error) {
	key, err := crypto.HexToECDSA(strings.TrimPrefix(keyHex, "0x"))
	if err != nil {
		return nil, errors.New("sepolia key: expected 32 bytes of hex")
	}
	return &Sender{c: c, key: key, from: crypto.PubkeyToAddress(key.PublicKey)}, nil
}

// Address is the sender's account.
func (s *Sender) Address() common.Address { return s.from }

// Client is the client the sender sends through.
func (s *Sender) Client() *Client { return s.c }

// Send calls method on contract to with value wei and waits for the receipt. The call is
// estimated first: a revert is returned as *contracts.RevertError without sending
// anything. A transaction mined but reverted is also an error.
func (s *Sender) Send(ctx context.Context, to common.Address, a abi.ABI, value *big.Int, method string, args ...any) (*types.Receipt, error) {
	data, err := a.Pack(method, args...)
	if err != nil {
		return nil, fmt.Errorf("pack %s: %w", method, err)
	}
	if value == nil {
		value = new(big.Int)
	}
	tx, err := s.send(ctx, to, a, value, data, method)
	if err != nil {
		return nil, err
	}
	rcpt, err := s.c.waitReceipt(ctx, tx.Hash())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if rcpt.Status != types.ReceiptStatusSuccessful {
		return rcpt, fmt.Errorf("%s: transaction %s reverted on-chain", method, tx.Hash())
	}
	slog.Info("sepolia transaction mined", "method", method, "tx", tx.Hash(), "block", rcpt.BlockNumber, "gas", rcpt.GasUsed)
	return rcpt, nil
}

func (s *Sender) send(ctx context.Context, to common.Address, a abi.ABI, value *big.Int, data []byte, method string) (*types.Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	msg := ethereum.CallMsg{From: s.from, To: &to, Value: value, Data: data}
	gas, err := s.c.eth.EstimateGas(ctx, msg)
	if r := revertOf(a, err); r != nil {
		return nil, r
	}
	if err != nil {
		return nil, fmt.Errorf("estimate %s: %w", method, err)
	}
	head, err := s.c.eth.HeaderByNumber(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("latest header: %w", err)
	}
	tip, err := s.c.eth.SuggestGasTipCap(ctx)
	if err != nil {
		return nil, fmt.Errorf("gas tip: %w", err)
	}
	baseFee := head.BaseFee
	if baseFee == nil {
		baseFee = new(big.Int)
	}
	nonce, err := s.c.eth.PendingNonceAt(ctx, s.from)
	if err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   s.c.chainID,
		Nonce:     nonce,
		GasTipCap: tip,
		// Twice the base fee survives several full blocks of base-fee growth.
		GasFeeCap: new(big.Int).Add(new(big.Int).Mul(baseFee, big.NewInt(2)), tip),
		Gas:       gas * gasMarginNum / gasMarginDen,
		To:        &to,
		Value:     value,
		Data:      data,
	})
	signed, err := types.SignTx(tx, types.LatestSignerForChainID(s.c.chainID), s.key)
	if err != nil {
		return nil, fmt.Errorf("sign %s: %w", method, err)
	}
	if err := s.c.eth.SendTransaction(ctx, signed); err != nil {
		return nil, fmt.Errorf("send %s: %w", method, err)
	}
	slog.Debug("sepolia transaction sent", "method", method, "tx", signed.Hash(), "nonce", nonce)
	return signed, nil
}

func (c *Client) waitReceipt(ctx context.Context, hash common.Hash) (*types.Receipt, error) {
	ctx, cancel := context.WithTimeout(ctx, receiptTimeout)
	defer cancel()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		r, err := c.eth.TransactionReceipt(ctx, hash)
		if err == nil {
			return r, nil
		}
		if !errors.Is(err, ethereum.NotFound) {
			slog.Warn("receipt lookup failed; retrying", "tx", hash, "err", err)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("transaction %s not mined: %w", hash, ctx.Err())
		case <-t.C:
		}
	}
}

// revertOf extracts a contract's custom error from an RPC error carrying revert data.
func revertOf(a abi.ABI, err error) *contracts.RevertError {
	var de rpc.DataError
	if err == nil || !errors.As(err, &de) {
		return nil
	}
	s, ok := de.ErrorData().(string)
	if !ok {
		return nil
	}
	data, decErr := hexutil.Decode(s)
	if decErr != nil {
		return nil
	}
	return contracts.DecodeRevert(a, data)
}
