package roles

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/chains/evm"
	"github.com/tessera-bridge/tessera/internal/contracts"
)

const (
	fakeChainID = 31337
	fakeWindow  = 60
	fakeHead    = 100
)

var fakeLC = common.HexToAddress("0x00000000000000000000000000000000000000c1")

// fakeSepolia is a node holding one light client: it serves the published submissions, their
// pending state and the challenges sent to it. A challenge resolves its header once mined.
type fakeSepolia struct {
	t   *testing.T
	abi abi.ABI

	mu         sync.Mutex
	logs       []*types.Log
	pending    map[[32]byte]contracts.PendingHeader
	behind     int           // pendingHeader calls still answered by a node without the header
	refuse     bool          // eth_sendRawTransaction fails
	mine       time.Duration // from sending to a receipt
	challenged map[[32]byte]int64
	mined      map[common.Hash]time.Time
	nonce      uint64
	balance    *big.Int
	unwanted   [32]byte // the header whose finalize fails
	finalized  map[[32]byte]bool
}

func newFakeSepolia(t *testing.T) *fakeSepolia {
	return &fakeSepolia{t: t, abi: contracts.MustABI(contracts.TendermintLightClient),
		pending: map[[32]byte]contracts.PendingHeader{}, challenged: map[[32]byte]int64{}, mined: map[common.Hash]time.Time{},
		balance: big.NewInt(1e18), finalized: map[[32]byte]bool{}}
}

// publish adds a pending header whose submission is data, in block.
func (f *fakeSepolia) publish(id byte, block uint64, data []byte) [32]byte {
	f.t.Helper()
	ev, err := submissionPublished.Inputs.NonIndexed().Pack(data)
	require.NoError(f.t, err)
	f.mu.Lock()
	defer f.mu.Unlock()
	key := [32]byte{id}
	f.logs = append(f.logs, &types.Log{Address: fakeLC, Topics: []common.Hash{submissionPublished.ID, key}, Data: ev,
		BlockNumber: block, TxHash: common.Hash{id, byte(len(f.logs))}, Index: uint(len(f.logs))})
	f.pending[key] = contracts.PendingHeader{SubmissionHash: crypto.Keccak256Hash(data), Submitter: common.Address{0xad},
		Height: 100, Deadline: uint64(time.Now().Add(fakeWindow * time.Second).Unix())} // #nosec G115 -- a current time
	return key
}

func (f *fakeSepolia) challenges() map[[32]byte]int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[[32]byte]int64{}
	for k, v := range f.challenged {
		out[k] = v
	}
	return out
}

func (f *fakeSepolia) call(data []byte) ([]byte, error) {
	m, err := f.abi.MethodById(data)
	if err != nil {
		return nil, err
	}
	switch m.Name {
	case "challengeWindow":
		return m.Outputs.Pack(uint64(fakeWindow))
	case "latestHeight":
		return m.Outputs.Pack(uint64(1))
	case "consensusState":
		return m.Outputs.Pack(contracts.ConsensusState{})
	case "pendingHeader":
		if f.behind > 0 {
			f.behind--
			return m.Outputs.Pack(contracts.PendingHeader{})
		}
		return m.Outputs.Pack(f.pending[[32]byte(data[4:36])])
	}
	f.t.Errorf("unexpected call %s", m.Name)
	return nil, nil
}

func (f *fakeSepolia) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage   `json:"id"`
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var result any
	var failure string
	switch req.Method {
	case "eth_chainId":
		result = hexutil.Uint64(fakeChainID)
	case "eth_blockNumber":
		result = hexutil.Uint64(fakeHead)
	case "eth_getBlockByNumber":
		result = &types.Header{Number: big.NewInt(fakeHead), Difficulty: new(big.Int), BaseFee: big.NewInt(1)}
	case "eth_maxPriorityFeePerGas":
		result = hexutil.Uint64(1)
	case "eth_estimateGas":
		result = hexutil.Uint64(800_000)
	case "eth_getBalance":
		result = (*hexutil.Big)(f.balance)
	case "eth_getTransactionCount":
		result = hexutil.Uint64(f.nonce)
	case "eth_getLogs":
		result = f.logs
	case "eth_call":
		var msg struct{ Input, Data hexutil.Bytes }
		_ = json.Unmarshal(req.Params[0], &msg)
		if len(msg.Input) == 0 {
			msg.Input = msg.Data
		}
		out, err := f.call(msg.Input)
		if err != nil {
			failure = err.Error()
		}
		result = hexutil.Bytes(out)
	case "eth_sendRawTransaction":
		if f.refuse {
			failure = "oversized data"
			break
		}
		var raw hexutil.Bytes
		_ = json.Unmarshal(req.Params[0], &raw)
		tx := new(types.Transaction)
		if err := tx.UnmarshalBinary(raw); err != nil {
			failure = err.Error()
			break
		}
		if m, err := f.abi.MethodById(tx.Data()); err == nil && m.Name == "finalize" {
			id := [32]byte(tx.Data()[4:36])
			if id == f.unwanted {
				failure = "refused by the node"
				break
			}
			f.finalized[id] = true
			f.nonce++
			f.mined[tx.Hash()] = time.Now()
			result = tx.Hash()
			break
		}
		args, err := f.abi.Methods["challengeSignature"].Inputs.Unpack(tx.Data()[4:])
		if err != nil {
			failure = err.Error()
			break
		}
		id := args[0].([32]byte) //nolint:forcetypeassert // the ABI fixes the type
		f.challenged[id] = args[3].(*big.Int).Int64()
		f.nonce++
		f.mined[tx.Hash()] = time.Now().Add(f.mine)
		result = tx.Hash()
	case "eth_getTransactionReceipt":
		var h common.Hash
		_ = json.Unmarshal(req.Params[0], &h)
		if at, ok := f.mined[h]; ok && time.Now().After(at) {
			result = &types.Receipt{Status: types.ReceiptStatusSuccessful, TxHash: h, BlockNumber: big.NewInt(fakeHead),
				Logs: []*types.Log{}, EffectiveGasPrice: big.NewInt(1)}
		}
	default:
		failure = "method not found: " + req.Method
	}
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}
	if failure != "" {
		delete(out, "result")
		out["error"] = map[string]any{"code": -32000, "message": failure}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func dialFake(t *testing.T, f *fakeSepolia) *evm.Sender {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := evm.Dial(t.Context(), srv.URL, fakeChainID)
	require.NoError(t, err)
	t.Cleanup(c.Close)
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	s, err := c.NewSender(hex.EncodeToString(crypto.FromECDSA(key)))
	require.NoError(t, err)
	return s
}

func startWatcher(t *testing.T, f *fakeSepolia) *Watcher {
	t.Helper()
	s := dialFake(t, f)
	// Neutron is only read for headers whose signatures are all valid; none here is.
	w, err := NewWatcher(t.Context(), fakeLC, s, nil, NewMetrics(prometheus.NewRegistry()))
	require.NoError(t, err)
	return w
}

func alerts(w *Watcher, name string) float64 { return alertCount(w.m, "watcher", name) }

func alertCount(m *Metrics, role, name string) float64 {
	reg := prometheus.NewRegistry()
	reg.MustRegister(m.alerts.WithLabelValues(role, name))
	got, err := reg.Gather()
	if err != nil || len(got) != 1 {
		return math.NaN()
	}
	return got[0].GetMetric()[0].GetCounter().GetValue()
}

// forged is the contract's fixture of a header with one broken signature, at index 2.
func forged(t *testing.T, change func(*contracts.HeaderSubmission)) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../../contracts-evm/test/fixtures/comet/synthetic-forged-signature.json")
	require.NoError(t, err)
	var fx struct {
		TrustedHeight uint64 `json:"trusted_height"`
		Submission    string `json:"submission"`
	}
	require.NoError(t, json.Unmarshal(raw, &fx))
	b, err := hex.DecodeString(strings.TrimPrefix(fx.Submission, "0x"))
	require.NoError(t, err)
	vals, err := contracts.MustABI(contracts.TendermintLightClient).Methods["submitHeader"].Inputs[1:].Unpack(b)
	require.NoError(t, err)
	sub, err := contracts.Convert[contracts.HeaderSubmission](vals[0])
	require.NoError(t, err)
	if change != nil {
		change(&sub)
	}
	data, err := contracts.EncodeSubmission(fx.TrustedHeight, sub)
	require.NoError(t, err)
	return data
}

// The contract accepts any vote time and round, so a forger chooses them. Values no honest
// validator can sign must be challenged like any other bad signature.
func TestWatcherChallengesVotesCometBFTCannotEncode(t *testing.T) {
	for name, change := range map[string]func(*contracts.HeaderSubmission){
		"ordinary values":      func(*contracts.HeaderSubmission) {},
		"vote time 2^64-1":     func(s *contracts.HeaderSubmission) { s.Commit.Signatures[2].TimeSeconds = math.MaxUint64 },
		"vote time year 10000": func(s *contracts.HeaderSubmission) { s.Commit.Signatures[2].TimeSeconds = 253402300800 },
		"vote nanos 2^32-1":    func(s *contracts.HeaderSubmission) { s.Commit.Signatures[2].TimeNanos = math.MaxUint32 },
		"round 2^32-1":         func(s *contracts.HeaderSubmission) { s.Commit.Round = math.MaxUint32 },
		"height 2^64-1":        func(s *contracts.HeaderSubmission) { s.Header.Height = math.MaxUint64 },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeSepolia(t)
			w := startWatcher(t, f)
			id := f.publish(1, 99, forged(t, change))
			require.NoError(t, w.Step(t.Context()))
			require.Contains(t, f.challenges(), id)
		})
	}
}

// A header the watcher cannot check is never taken for a good one.
func TestWatcherKeepsAHeaderItCannotCheck(t *testing.T) {
	f := newFakeSepolia(t)
	w := startWatcher(t, f)
	f.publish(1, 99, []byte("not a submission"))
	good := f.publish(2, 99, forged(t, nil))
	require.Error(t, w.Step(t.Context()))
	require.Error(t, w.Step(t.Context()), "still open: it is checked again")
	require.InDelta(t, 2, alerts(w, "check_failed"), 0)
	require.Contains(t, f.challenges(), good, "the others are not held up")
}

// Public RPCs balance over nodes: one may serve the log and another not know the header yet.
func TestWatcherChecksAgainWhenTheNodeIsBehind(t *testing.T) {
	f := newFakeSepolia(t)
	f.behind = 1
	w := startWatcher(t, f)
	id := f.publish(1, 99, forged(t, nil))
	require.NoError(t, w.Step(t.Context()))
	require.Empty(t, f.challenges())
	require.NoError(t, w.Step(t.Context()))
	require.Contains(t, f.challenges(), id)
}

// A pending ID does not cover the signatures, so a reorg can put another submission under
// an ID that was already checked.
func TestWatcherChecksANewSubmissionUnderAKnownID(t *testing.T) {
	f := newFakeSepolia(t)
	w := startWatcher(t, f)
	id := f.publish(1, 99, forged(t, nil))
	require.NoError(t, w.Step(t.Context()))
	require.EqualValues(t, 2, f.challenges()[id])

	f.mu.Lock()
	f.logs = nil
	f.mu.Unlock()
	f.publish(1, 99, forged(t, func(s *contracts.HeaderSubmission) { s.Commit.Signatures[0].Signature[10] ^= 0xff }))
	require.NoError(t, w.Step(t.Context()))
	require.EqualValues(t, 0, f.challenges()[id])
}

// Many forged headers at once must all be challenged inside the window, so a challenge
// cannot wait for the one before it to be mined.
func TestWatcherChallengesAFloodTogether(t *testing.T) {
	f := newFakeSepolia(t)
	f.mine = 2 * time.Second
	w := startWatcher(t, f)
	const n = 6
	for i := range byte(n) {
		f.publish(i+1, 99, forged(t, nil))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_ = w.Step(ctx)
	require.Len(t, f.challenges(), n)
}

// A forged header whose challenge does not go through needs the guardian before its window ends.
func TestWatcherAlertsWhenAChallengeCannotBeSent(t *testing.T) {
	f := newFakeSepolia(t)
	f.refuse = true
	w := startWatcher(t, f)
	id := f.publish(1, 99, forged(t, nil))
	require.Error(t, w.Step(t.Context()))
	require.InDelta(t, 1, alerts(w, "challenge_failed"), 0)
	f.mu.Lock()
	f.refuse = false
	f.mu.Unlock()
	require.NoError(t, w.Step(t.Context()))
	require.Contains(t, f.challenges(), id)
}

type panicking struct{ steps int }

func (*panicking) Name() string { return "panicking" }
func (p *panicking) Step(context.Context) error {
	p.steps++
	panic("a bug")
}

// One role's bug must not stop the watcher running beside it.
func TestRunnerSurvivesAPanic(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	p := &panicking{}
	r := NewRunner(p, NewMetrics(prometheus.NewRegistry()))
	require.NoError(t, r.Run(ctx, 5*time.Millisecond))
	require.Greater(t, p.steps, 1)
	require.Error(t, r.Ready(time.Nanosecond))
}

func relayOn(s *evm.Sender) *HeaderRelay {
	return &HeaderRelay{lc: newTMClient(s.Client(), fakeLC), sender: s, m: NewMetrics(prometheus.NewRegistry()),
		trusting: time.Hour, own: map[[32]byte]ownHeader{}, resolved: map[[32]byte]bool{}, inflight: map[uint64]time.Time{}}
}

// The fake always answers with an empty state, as a node does that has not yet seen the block
// which finalized the height another node named.
func TestHeaderRelayWaitsForANodeThatLagsBehind(t *testing.T) {
	r := relayOn(dialFake(t, newFakeSepolia(t)))
	for range unseenLimit - 1 {
		require.NoError(t, r.advance(t.Context(), nil, time.Now()))
	}
	require.ErrorContains(t, r.advance(t.Context(), nil, time.Now()), "has been empty")
	require.Zero(t, alertCount(r.m, "header-relay", "trust_expired"), "no owner recovery is asked for")
}

func TestHeaderRelayFinalizesPastAHeaderThatFails(t *testing.T) {
	f := newFakeSepolia(t)
	f.unwanted = [32]byte{5}
	r := relayOn(dialFake(t, f))
	for i := range byte(10) {
		r.own[[32]byte{i}] = ownHeader{height: uint64(i)}
	}
	require.ErrorContains(t, r.finalize(t.Context(), nil, time.Now()), "refused by the node")
	require.Len(t, f.finalized, 9)
	require.Contains(t, r.own, f.unwanted, "tried again next step")
}

func TestReserveKeepsGasForChallenges(t *testing.T) {
	f := newFakeSepolia(t)
	s := dialFake(t, f)
	m := NewMetrics(prometheus.NewRegistry())
	need := big.NewInt(watchReserve * 1e9) // at the 1 gwei floor: the fake's price is lower

	f.balance = new(big.Int).Sub(need, big.NewInt(1))
	r := reserve{keep: true}
	ok, err := r.spare(t.Context(), "executor", s, m)
	require.NoError(t, err)
	require.False(t, ok)
	require.InDelta(t, 1, alertCount(m, "executor", "low_balance"), 0)

	f.balance = need
	ok, err = r.spare(t.Context(), "executor", s, m)
	require.NoError(t, err)
	require.True(t, ok)

	f.balance = new(big.Int)
	ok, err = (&reserve{}).spare(t.Context(), "executor", s, m)
	require.NoError(t, err)
	require.True(t, ok, "a key that watches nothing may be spent")
}
