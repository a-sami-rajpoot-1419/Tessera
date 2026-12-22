package roles

import (
	"testing"
	"time"

	"github.com/tessera-bridge/tessera/internal/ethereum"
	"github.com/tessera-bridge/tessera/internal/store"
)

func TestNeededHeight(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	fresh := now.Add(-time.Minute)
	trusting := 10 * time.Hour
	msgs := []store.PendingMessage{{SentBlock: 90}, {SentBlock: 120}, {SentBlock: 99}}
	cases := []struct {
		name    string
		latest  uint64
		at      time.Time
		msgs    []store.PendingMessage
		covered uint64
		want    uint64
	}{
		{"nothing waiting", 100, fresh, nil, 0, 0},
		{"messages already provable", 121, fresh, msgs, 0, 0},
		{"newest message needs S+1", 100, fresh, msgs, 0, 121},
		{"a header of ours covers it", 100, fresh, msgs, 121, 0},
		{"a lower header of ours does not", 100, fresh, msgs, 110, 121},
		{"message exactly at latest needs one more", 120, fresh, msgs, 0, 121},
		{"trust half expired", 100, now.Add(-trusting/2 - time.Second), nil, 0, 101},
		{"trust half expired but covered", 100, now.Add(-trusting/2 - time.Second), nil, 101, 0},
	}
	for _, c := range cases {
		if got := neededHeight(c.latest, c.at, now, trusting, c.msgs, c.covered); got != c.want {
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
