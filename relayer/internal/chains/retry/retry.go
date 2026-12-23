// Package retry runs an RPC call with capped exponential backoff and full jitter.
// Attempts are bounded: after the last one the error is returned, never swallowed.
package retry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- backoff jitter, not a secret
	"time"
)

// Policy bounds the retries of one call.
type Policy struct {
	Attempts   int           // total tries, including the first
	Base       time.Duration // backoff before the second try
	Max        time.Duration // backoff ceiling
	PerAttempt time.Duration // timeout of each try
}

// Default suits public RPC endpoints: about a minute of retrying in the worst case.
var Default = Policy{Attempts: 6, Base: 500 * time.Millisecond, Max: 20 * time.Second, PerAttempt: 30 * time.Second}

type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// Permanent marks an error that retrying cannot fix (a bad request, a wrong chain).
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}

type expectedError struct{ err error }

func (e expectedError) Error() string { return e.err.Error() }
func (e expectedError) Unwrap() error { return e.err }

// Expected marks a failure that normal operation produces and the next try clears. It is
// retried like any other, but logged at debug level, so warnings keep meaning something.
func Expected(err error) error {
	if err == nil {
		return nil
	}
	return expectedError{err}
}

// Do calls fn until it succeeds, returns a Permanent error, the attempts run out, or ctx ends.
func Do(ctx context.Context, p Policy, op string, fn func(ctx context.Context) error) error {
	var err error
	for attempt := 1; ; attempt++ {
		callCtx, cancel := context.WithTimeout(ctx, p.PerAttempt)
		err = fn(callCtx)
		cancel()
		if err == nil {
			return nil
		}
		var perm permanentError
		if errors.As(err, &perm) {
			return fmt.Errorf("%s: %w", op, perm.err)
		}
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w", op, ctx.Err())
		}
		if attempt >= p.Attempts {
			return fmt.Errorf("%s: giving up after %d attempts: %w", op, attempt, err)
		}
		wait := backoff(p, attempt)
		level := slog.LevelWarn
		if errors.As(err, new(expectedError)) {
			level = slog.LevelDebug
		}
		slog.Log(ctx, level, "rpc call failed; retrying", "op", op, "attempt", attempt, "wait", wait, "err", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", op, ctx.Err())
		case <-time.After(wait):
		}
	}
}

// backoff is uniformly random in [0, min(Max, Base·2^(attempt-1))] ("full jitter").
func backoff(p Policy, attempt int) time.Duration {
	ceiling := p.Base << (attempt - 1)
	if ceiling > p.Max || ceiling <= 0 {
		ceiling = p.Max
	}
	return time.Duration(rand.Int64N(int64(ceiling) + 1)) // #nosec G404 -- jitter, not security
}
