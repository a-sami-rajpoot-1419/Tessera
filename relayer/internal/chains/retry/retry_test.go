package retry

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var fast = Policy{Attempts: 4, Base: time.Millisecond, Max: 4 * time.Millisecond, PerAttempt: time.Second}

func TestRetriesTransientErrorsUpToTheCap(t *testing.T) {
	calls := 0
	err := Do(context.Background(), fast, "op", func(context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("transient")
		}
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 3, calls)

	calls = 0
	err = Do(context.Background(), fast, "op", func(context.Context) error { calls++; return errors.New("down") })
	require.ErrorContains(t, err, "giving up after 4 attempts")
	require.Equal(t, 4, calls)
}

func TestPermanentErrorsAreNotRetried(t *testing.T) {
	sentinel := errors.New("wrong chain")
	calls := 0
	err := Do(context.Background(), fast, "op", func(context.Context) error { calls++; return Permanent(sentinel) })
	require.ErrorIs(t, err, sentinel)
	require.Equal(t, 1, calls)
	require.Nil(t, Permanent(nil))
}

func TestCancellationStopsRetrying(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	slow := Policy{Attempts: 100, Base: time.Hour, Max: time.Hour, PerAttempt: time.Second}
	calls := 0
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	err := Do(ctx, slow, "op", func(context.Context) error { calls++; return errors.New("x") })
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, calls)
}

func TestEachAttemptHasItsOwnDeadline(t *testing.T) {
	p := Policy{Attempts: 2, Base: time.Millisecond, Max: time.Millisecond, PerAttempt: 10 * time.Millisecond}
	err := Do(context.Background(), p, "op", func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestBackoffStaysWithinBounds(t *testing.T) {
	p := Policy{Base: 100 * time.Millisecond, Max: time.Second}
	for attempt := 1; attempt < 80; attempt++ {
		for range 50 {
			d := backoff(p, attempt)
			require.GreaterOrEqual(t, d, time.Duration(0))
			require.LessOrEqual(t, d, min(p.Max, p.Base<<min(attempt-1, 20)))
		}
	}
}

func TestExpectedErrorsAreRetriedWithoutAWarning(t *testing.T) {
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil))) // info and above
	t.Cleanup(func() { slog.SetDefault(old) })

	run := func(wrap func(error) error) error {
		calls := 0
		return Do(context.Background(), fast, "op", func(context.Context) error {
			calls++
			if calls == 1 {
				return wrap(errors.New("a block behind"))
			}
			return nil
		})
	}
	require.NoError(t, run(Expected))
	require.Empty(t, out.String())
	require.NoError(t, run(func(e error) error { return e }))
	require.Contains(t, out.String(), "a block behind")

	// It still fails when it does not clear.
	sentinel := errors.New("a block behind")
	err := Do(context.Background(), fast, "op", func(context.Context) error { return Expected(sentinel) })
	require.ErrorIs(t, err, sentinel)
	require.ErrorContains(t, err, "giving up after 4 attempts")
	require.NoError(t, Expected(nil))
}
