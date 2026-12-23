package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tessera-bridge/tessera/internal/store"
)

type fakeQueue struct {
	waiting  bool
	ready    []bool
	finished []*store.ForgedHeader
}

func (q *fakeQueue) PollAttack(_ context.Context, _ []byte, ready bool) (int64, bool, error) {
	q.ready = append(q.ready, ready)
	claimed := q.waiting && ready
	if claimed {
		q.waiting = false
	}
	return 7, claimed, nil
}

func (q *fakeQueue) FinishAttack(ctx context.Context, id int64, h *store.ForgedHeader) error {
	if id != 7 {
		return errors.New("wrong request")
	}
	q.finished = append(q.finished, h)
	return ctx.Err()
}

func TestServeForgesOncePerRequestAndNeedsABond(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	funded, bondReads, forged := false, 0, 0
	var forgeErr error
	want := &store.ForgedHeader{Height: 5}
	q := &fakeQueue{waiting: true}
	d := &demo{
		q: q, now: func() time.Time { return now },
		bond: func(context.Context) (bool, error) {
			bondReads++
			if !funded {
				return false, errors.New("insufficient funds")
			}
			return true, nil
		},
		forge: func(context.Context) (*store.ForgedHeader, error) { forged++; return want, forgeErr },
	}

	require.NoError(t, d.step(ctx))
	require.Zero(t, forged, "no bond, no attack")
	funded = true
	require.NoError(t, d.step(ctx))
	require.Equal(t, 1, bondReads, "the bond is not read on every poll")

	now = now.Add(bondEvery)
	require.NoError(t, d.step(ctx))
	require.Equal(t, 1, forged)
	require.Equal(t, []*store.ForgedHeader{want}, q.finished)

	// The bond is spent: the service says so until it has read it again.
	require.NoError(t, d.step(ctx))
	require.Equal(t, []bool{false, false, true, false}, q.ready)
	require.Equal(t, 1, forged)

	// A failed submission is recorded as one, even when the service is being stopped.
	now = now.Add(bondEvery)
	q.waiting, forgeErr = true, errors.New("rpc down")
	stopping, stop := context.WithCancel(ctx)
	d.forge = func(context.Context) (*store.ForgedHeader, error) { stop(); return nil, forgeErr }
	require.NoError(t, d.step(stopping))
	require.Equal(t, []*store.ForgedHeader{want, nil}, q.finished)
}
