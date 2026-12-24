package evm

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"slices"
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
	// bumpAfter is how long a transaction may wait before it is sent again with a higher
	// fee: two blocks. A stuck one holds up every later nonce of its key.
	bumpAfter = 24 * time.Second
	// bumpNum/Den raises both fees by a quarter; nodes refuse a replacement below a tenth.
	bumpNum, bumpDen = 5, 4
)

var (
	// maxFeeCap ends the raising of fees: 500 gwei.
	maxFeeCap = big.NewInt(500_000_000_000)
	// minReservePrice is the lowest gas price a reserve is valued at: 1 gwei. A testnet's price
	// can be a thousand times lower for days, and rise within the hour.
	minReservePrice = big.NewInt(1_000_000_000)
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
	c         *Client
	key       *ecdsa.PrivateKey
	from      common.Address
	bumpAfter time.Duration

	mu       sync.Mutex
	inflight map[uint64]*flight // by nonce: sent, not known to be mined
}

// flight is one transaction on its way, in every version sent: any of them can be mined.
type flight struct {
	tx     *types.Transaction // the newest version
	hashes []common.Hash
	sentAt time.Time
	method string
}

// NewSender loads a hex private key (with or without 0x). The key is never logged.
func (c *Client) NewSender(keyHex string) (*Sender, error) {
	key, err := crypto.HexToECDSA(strings.TrimPrefix(keyHex, "0x"))
	if err != nil {
		return nil, errors.New("sepolia key: expected 32 bytes of hex")
	}
	return &Sender{c: c, key: key, from: crypto.PubkeyToAddress(key.PublicKey),
		bumpAfter: bumpAfter, inflight: map[uint64]*flight{}}, nil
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
	f, err := s.send(ctx, to, a, value, data, method)
	if err != nil {
		return nil, err
	}
	rcpt, err := s.waitReceipt(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if rcpt.Status != types.ReceiptStatusSuccessful {
		return rcpt, fmt.Errorf("%s: transaction %s reverted on-chain", method, rcpt.TxHash)
	}
	slog.Info("sepolia transaction mined", "method", method, "tx", rcpt.TxHash, "block", rcpt.BlockNumber, "gas", rcpt.GasUsed)
	return rcpt, nil
}

func (s *Sender) send(ctx context.Context, to common.Address, a abi.ABI, value *big.Int, data []byte, method string) (*flight, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.speedUp(ctx) // one left behind by an earlier call would hold this one up
	msg := ethereum.CallMsg{From: s.from, To: &to, Value: value, Data: data}
	gas, err := s.c.eth.EstimateGas(ctx, msg)
	if r := revertOf(a, err); r != nil {
		return nil, r
	}
	if err != nil {
		return nil, fmt.Errorf("estimate %s: %w", method, err)
	}
	tip, feeCap, err := s.fees(ctx)
	if err != nil {
		return nil, err
	}
	nonce, err := s.c.eth.PendingNonceAt(ctx, s.from)
	if err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}
	for n := range s.inflight {
		nonce = max(nonce, n+1) // the node may not have seen our newest transaction
	}
	tx := types.NewTx(&types.DynamicFeeTx{
		ChainID:   s.c.chainID,
		Nonce:     nonce,
		GasTipCap: tip,
		GasFeeCap: feeCap,
		Gas:       gas * gasMarginNum / gasMarginDen,
		To:        &to,
		Value:     value,
		Data:      data,
	})
	f := &flight{method: method}
	if err := s.broadcast(ctx, f, tx); err != nil {
		return nil, err
	}
	s.inflight[nonce] = f
	return f, nil
}

// broadcast signs tx and sends it as the newest version of f.
func (s *Sender) broadcast(ctx context.Context, f *flight, tx *types.Transaction) error {
	signed, err := types.SignTx(tx, types.LatestSignerForChainID(s.c.chainID), s.key)
	if err != nil {
		return fmt.Errorf("sign %s: %w", f.method, err)
	}
	if err := s.c.eth.SendTransaction(ctx, signed); err != nil {
		return fmt.Errorf("send %s: %w", f.method, err)
	}
	f.tx, f.sentAt = signed, time.Now()
	f.hashes = append(f.hashes, signed.Hash())
	slog.Debug("sepolia transaction sent", "method", f.method, "tx", signed.Hash(), "nonce", signed.Nonce())
	return nil
}

// fees are the tip and fee cap to send with now.
func (s *Sender) fees(ctx context.Context) (tip, feeCap *big.Int, err error) {
	head, err := s.c.eth.HeaderByNumber(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("latest header: %w", err)
	}
	if tip, err = s.c.eth.SuggestGasTipCap(ctx); err != nil {
		return nil, nil, fmt.Errorf("gas tip: %w", err)
	}
	baseFee := head.BaseFee
	if baseFee == nil {
		baseFee = new(big.Int)
	}
	// Twice the base fee survives several full blocks of base-fee growth.
	return tip, new(big.Int).Add(new(big.Int).Mul(baseFee, big.NewInt(2)), tip), nil
}

// Affords reports whether the account can pay for gas at today's price, or at 1 gwei when
// that is higher.
func (s *Sender) Affords(ctx context.Context, gas uint64) (bool, error) {
	_, price, err := s.fees(ctx)
	if err != nil {
		return false, err
	}
	if price.Cmp(minReservePrice) < 0 {
		price = minReservePrice
	}
	have, err := s.c.eth.BalanceAt(ctx, s.from, nil)
	if err != nil {
		return false, fmt.Errorf("balance of %s: %w", s.from, err)
	}
	return have.Cmp(new(big.Int).Mul(price, new(big.Int).SetUint64(gas))) >= 0, nil
}

// speedUp sends every transaction that has waited too long again with higher fees, under the
// same nonce, so at most one version is mined. The caller holds the lock. A failure is only
// logged: the earlier version is still out there, and the next call tries again.
func (s *Sender) speedUp(ctx context.Context) {
	waiting := false
	for _, f := range s.inflight {
		waiting = waiting || time.Since(f.sentAt) >= s.bumpAfter
	}
	if !waiting {
		return
	}
	mined, err := s.c.eth.NonceAt(ctx, s.from, nil)
	if err != nil {
		slog.Warn("cannot tell which transactions are mined", "err", err)
		return
	}
	for nonce, f := range s.inflight {
		if nonce < mined {
			delete(s.inflight, nonce)
			continue
		}
		if time.Since(f.sentAt) < s.bumpAfter {
			continue
		}
		f.sentAt = time.Now() // also after a failure, so it is not retried every second
		if err := s.replace(ctx, f); err != nil {
			slog.Warn("transaction not mined, and not replaced", "method", f.method, "tx", f.tx.Hash(), "nonce", nonce, "err", err)
			continue
		}
		slog.Info("transaction not mined; sent again with a higher fee", "method", f.method, "tx", f.tx.Hash(), "nonce", nonce, "version", len(f.hashes))
	}
}

func (s *Sender) replace(ctx context.Context, f *flight) error {
	tip, feeCap, err := s.fees(ctx)
	if err != nil {
		return err
	}
	atLeast := func(now, before *big.Int) *big.Int {
		raised := new(big.Int).Mul(before, big.NewInt(bumpNum))
		raised.Div(raised, big.NewInt(bumpDen)).Add(raised, common.Big1)
		if now.Cmp(raised) > 0 {
			return now
		}
		return raised
	}
	tip, feeCap = atLeast(tip, f.tx.GasTipCap()), atLeast(feeCap, f.tx.GasFeeCap())
	if feeCap.Cmp(maxFeeCap) > 0 {
		return fmt.Errorf("a fee cap of %s wei is above the limit of %s", feeCap, maxFeeCap)
	}
	return s.broadcast(ctx, f, types.NewTx(&types.DynamicFeeTx{
		ChainID: s.c.chainID, Nonce: f.tx.Nonce(), GasTipCap: tip, GasFeeCap: feeCap,
		Gas: f.tx.Gas(), To: f.tx.To(), Value: f.tx.Value(), Data: f.tx.Data(),
	}))
}

// waitReceipt waits until any version of f is mined, raising its fee while it is not.
func (s *Sender) waitReceipt(ctx context.Context, f *flight) (*types.Receipt, error) {
	ctx, cancel := context.WithTimeout(ctx, receiptTimeout)
	defer cancel()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		s.mu.Lock()
		s.speedUp(ctx)
		hashes := slices.Clone(f.hashes)
		s.mu.Unlock()
		for _, hash := range hashes {
			r, err := s.c.eth.TransactionReceipt(ctx, hash)
			if err == nil {
				s.mu.Lock()
				delete(s.inflight, f.tx.Nonce())
				s.mu.Unlock()
				return r, nil
			}
			if !errors.Is(err, ethereum.NotFound) && ctx.Err() == nil {
				slog.Warn("receipt lookup failed; retrying", "tx", hash, "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("transaction %s not mined: %w", hashes[len(hashes)-1], ctx.Err())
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
