package roles

import (
	"bytes"
	"errors"
	"math/big"
	"testing"
	"time"

	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/tessera-bridge/tessera/internal/chains/cosmos"
	"github.com/tessera-bridge/tessera/internal/contracts"
	"github.com/tessera-bridge/tessera/internal/ethereum"
	"github.com/tessera-bridge/tessera/internal/store"
)

func TestNeededHeight(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	fresh := now.Add(-time.Minute)
	trusting := 10 * time.Hour
	const newest = 120 // block of the newest message waiting
	cases := []struct {
		name    string
		latest  uint64
		at      time.Time
		newest  uint64
		covered uint64
		want    uint64
	}{
		{"nothing waiting", 100, fresh, 0, 0, 0},
		{"messages already provable", 121, fresh, newest, 0, 0},
		{"newest message needs S+1", 100, fresh, newest, 0, 121},
		{"a header of ours covers it", 100, fresh, newest, 121, 0},
		{"a lower header of ours does not", 100, fresh, newest, 110, 121},
		{"message exactly at latest needs one more", 120, fresh, newest, 0, 121},
		{"trust half expired", 100, now.Add(-trusting/2 - time.Second), 0, 0, 101},
		{"trust half expired but covered", 100, now.Add(-trusting/2 - time.Second), 0, 101, 0},
	}
	for _, c := range cases {
		if got := neededHeight(c.latest, c.at, now, trusting, c.newest, c.covered); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestNextUpdate(t *testing.T) {
	const P = 1445
	slot := func(period, off uint64) uint64 { return period*ethereum.SlotsPerPeriod + off }
	up := func(sig, fin uint64) ethereum.Update {
		return ethereum.Update{SignatureSlot: sig, AttestedSlot: sig - 1, FinalizedSlot: fin}
	}
	cases := []struct {
		name      string
		store     uint64
		nextKnown bool
		latest    ethereum.Update
		kind      updateKind
		period    uint64
	}{
		{"next committee unknown: learn it", slot(P, 100), false, up(slot(P, 300), slot(P, 200)), updatePeriod, P},
		{"newer finality in the period", slot(P, 100), true, up(slot(P, 300), slot(P, 200)), updateFinality, 0},
		{"finality signed in the next period rotates", slot(P, 100), true, up(slot(P+1, 10), slot(P, 8000)), updateFinality, 0},
		{"nothing newer", slot(P, 200), true, up(slot(P, 300), slot(P, 200)), updateNone, 0},
		{"two periods behind: follow one period", slot(P, 100), true, up(slot(P+2, 10), slot(P+1, 9000)), updatePeriod, P + 1},
	}
	for _, c := range cases {
		k, p := nextUpdate(c.store, c.nextKnown, c.latest)
		if k != c.kind || p != c.period {
			t.Errorf("%s: got (%d, %d), want (%d, %d)", c.name, k, p, c.kind, c.period)
		}
	}
}

func TestBackoffGrowsAndResets(t *testing.T) {
	b := newBackoff()
	id := [32]byte{1}
	now := time.Unix(0, 0)
	if !b.ready(id, now) {
		t.Fatal("new item not ready")
	}
	if d := b.failed(id, now); d != backoffBase {
		t.Fatalf("first backoff %s", d)
	}
	if b.ready(id, now.Add(backoffBase-time.Second)) || !b.ready(id, now.Add(backoffBase)) {
		t.Fatal("ready before or not after the backoff")
	}
	var d time.Duration
	for range 20 {
		d = b.failed(id, now)
	}
	if d != backoffMax {
		t.Fatalf("backoff not capped: %s", d)
	}
	b.done(id)
	if !b.ready(id, now) {
		t.Fatal("done item not ready")
	}
}

// The event's data is abi.encode(bytes): an offset and a length before the submission.
// The watcher must hash the submission, not the raw data, to match submissionHash.
func TestPublishedSubmissionUnpacksTheEventData(t *testing.T) {
	sub := []byte("abi.encode(trustedHeight, submission) stands here")
	data, err := submissionPublished.Inputs.NonIndexed().Pack(sub)
	if err != nil {
		t.Fatal(err)
	}
	got, err := publishedSubmission(data)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(sub) || len(data) == len(sub) {
		t.Fatalf("got %q", got)
	}
	if _, err := publishedSubmission(data[:40]); err == nil {
		t.Fatal("truncated data accepted")
	}
}

// The header relay finalizes its own headers from the submit receipt, without waiting for
// the index: the pending ID, height and deadline come from the HeaderSubmitted event.
func TestSubmittedHeaderReadsTheReceipt(t *testing.T) {
	lc := common.HexToAddress("0x00000000000000000000000000000000000000c1")
	id := common.HexToHash("0xabc0000000000000000000000000000000000000000000000000000000000001")
	data, err := headerSubmitted.Inputs.NonIndexed().Pack(uint64(99), [32]byte{1}, [32]byte{2}, uint64(1_700_000_060))
	if err != nil {
		t.Fatal(err)
	}
	event := &types.Log{
		Address: lc,
		Topics: []common.Hash{headerSubmitted.ID, id, common.BigToHash(big.NewInt(100)),
			common.BytesToHash(common.HexToAddress("0x00000000000000000000000000000000000000a1").Bytes())},
		Data: data,
	}
	other := &types.Log{Address: common.HexToAddress("0x00000000000000000000000000000000000000b0"), Topics: event.Topics, Data: data}

	gotID, h, err := submittedHeader(lc, []*types.Log{other, event})
	if err != nil {
		t.Fatal(err)
	}
	if gotID != [32]byte(id) || h.height != 100 || !h.deadline.Equal(time.Unix(1_700_000_060, 0)) {
		t.Fatalf("got %x %+v", gotID, h)
	}
	if _, _, err := submittedHeader(lc, []*types.Log{other}); err == nil {
		t.Fatal("an event from another contract was accepted")
	}
}

// The watcher tells a state Neutron had from one it never had, and from one its own Neutron
// node cannot judge yet.
func TestSameState(t *testing.T) {
	at := time.Unix(1_700_000_000, 123).UTC()
	header := func(height int64, tm time.Time) *cmttypes.Header {
		return &cmttypes.Header{Height: height, Time: tm, AppHash: bytes.Repeat([]byte{1}, 32),
			ValidatorsHash: bytes.Repeat([]byte{2}, 32), NextValidatorsHash: bytes.Repeat([]byte{3}, 32)}
	}
	good := contracts.ConsensusState{AppHash: [32]byte(bytes.Repeat([]byte{1}, 32)), ValidatorsHash: [32]byte(bytes.Repeat([]byte{2}, 32)),
		NextValidatorsHash: [32]byte(bytes.Repeat([]byte{3}, 32)), TimestampNs: uint64(at.UnixNano())}
	with := func(f func(*contracts.ConsensusState)) contracts.ConsensusState { c := good; f(&c); return c }
	for _, tc := range []struct {
		name           string
		cs             contracts.ConsensusState
		h              *cmttypes.Header
		matches, known bool
	}{
		{"Neutron's own state", good, header(100, at), true, true},
		{"another app hash", with(func(c *contracts.ConsensusState) { c.AppHash[0]++ }), header(100, at), false, true},
		{"another validator set", with(func(c *contracts.ConsensusState) { c.ValidatorsHash[0]++ }), header(100, at), false, true},
		{"another next validator set", with(func(c *contracts.ConsensusState) { c.NextValidatorsHash[0]++ }), header(100, at), false, true},
		{"another time", with(func(c *contracts.ConsensusState) { c.TimestampNs++ }), header(100, at), false, true},
		{"above Neutron's head, no newer than it", good, header(99, at), false, true},
		{"above the head of a node that is behind", good, header(99, at.Add(-time.Second)), false, false},
	} {
		if m, k := sameState(tc.cs, 100, tc.h); m != tc.matches || k != tc.known {
			t.Errorf("%s: matches %v known %v", tc.name, m, k)
		}
	}
}

func TestLostRaceIsNotAFailure(t *testing.T) {
	reverted := errors.New("execute: transaction 0x1 reverted on-chain")
	down := errors.New("rpc down")
	inbox := func(done bool, err error) func() (bool, error) { return func() (bool, error) { return done, err } }

	if err := lostRace(reverted, inbox(true, nil)); err != nil {
		t.Fatalf("delivered by another executor, got %v", err)
	}
	if err := lostRace(reverted, inbox(false, nil)); !errors.Is(err, reverted) {
		t.Fatalf("a real failure must stay one, got %v", err)
	}
	if err := lostRace(reverted, inbox(false, down)); !errors.Is(err, reverted) || !errors.Is(err, down) {
		t.Fatalf("both failures must be kept, got %v", err)
	}
	refused := &contracts.RevertError{Name: "AlreadyExecuted"}
	if err := lostRace(refused, func() (bool, error) { t.Fatal("needs no second read"); return false, nil }); err != nil {
		t.Fatalf("refused as already executed, got %v", err)
	}
}

func TestRefusalLeavesAloneOnlyWhatCannotOrShouldNotBeDelivered(t *testing.T) {
	app := store.Hash{31: 9}
	payload := func(amount int64) []byte {
		b := make([]byte, 128)
		b[31] = 20
		b[32] = 1 // recipient
		big.NewInt(amount).FillBytes(b[64:96])
		return b
	}
	fee := big.NewInt(5)
	cases := []struct {
		name   string
		p      store.PendingMessage
		minFee *big.Int
		want   string
	}{
		{"at the hourly capacity", store.PendingMessage{DstApp: app, Payload: payload(100), Fee: fee}, nil, ""},
		{"above it: no hour is long enough", store.PendingMessage{DstApp: app, Payload: payload(101), Fee: fee}, nil, aboveCapacity},
		{"another app has its own limits", store.PendingMessage{DstApp: store.Hash{1}, Payload: payload(101)}, nil, ""},
		{"free, and free is accepted", store.PendingMessage{DstApp: app, Payload: payload(1), Fee: new(big.Int)}, nil, ""},
		{"below the operator's minimum", store.PendingMessage{DstApp: app, Payload: payload(1), Fee: fee}, big.NewInt(6), feeTooLow},
		{"at the minimum", store.PendingMessage{DstApp: app, Payload: payload(1), Fee: fee}, fee, ""},
		{"an app without fees pays none", store.PendingMessage{DstApp: store.Hash{1}}, fee, feeTooLow},
	}
	for _, c := range cases {
		if got := refusal(c.p, app, big.NewInt(100), c.minFee); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNotProvenIsOneAnswerOnly(t *testing.T) {
	q := func(log string) error { return &cosmos.QueryError{Log: log} }
	if !notProven(q("Generic error: execution block 7 is not proven: query wasm contract failed"), 7) {
		t.Error("the light client's answer was not recognized")
	}
	for _, log := range []string{"contract: not found", "execution block 77 is not proven", "execution block 8 is not proven"} {
		if notProven(q(log), 7) {
			t.Errorf("%q hides a real failure", log)
		}
	}
}
