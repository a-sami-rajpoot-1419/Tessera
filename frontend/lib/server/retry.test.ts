import { describe, expect, it } from 'vitest';
import { RetryExhaustedError, retryAfterMs, withRetry, type RetryPolicy } from './retry';

const policy: RetryPolicy = { retries: 3, baseMs: 100, maxMs: 400, timeoutMs: 1_000, deadlineMs: 10_000 };

function harness() {
  let t = 0;
  const waits: number[] = [];
  return {
    waits,
    deps: {
      now: () => t,
      random: () => 0.5,
      sleep: async (ms: number) => {
        waits.push(ms);
        t += ms;
      },
    },
  };
}

const transient = new Error('transient');
const fatal = new Error('fatal');
const classify = (e: unknown) => ({ retry: e === transient });

describe('withRetry', () => {
  it('returns the first success', async () => {
    const h = harness();
    let calls = 0;
    const v = await withRetry(async () => (++calls < 3 ? Promise.reject(transient) : 'ok'), policy, classify, h.deps);
    expect(v).toBe('ok');
    expect(calls).toBe(3);
    expect(h.waits).toEqual([50, 100]); // half of 100, then of 200 (jitter fixed at 0.5)
  });

  it('stops after the retry cap and keeps the last error', async () => {
    const h = harness();
    let calls = 0;
    const err = await withRetry(async () => {
      calls++;
      throw transient;
    }, policy, classify, h.deps).catch((e) => e);
    expect(err).toBeInstanceOf(RetryExhaustedError);
    expect((err as RetryExhaustedError).attempts).toBe(4);
    expect((err as RetryExhaustedError).last).toBe(transient);
    expect(calls).toBe(4);
    expect(h.waits).toEqual([50, 100, 200]); // capped at maxMs * 0.5
  });

  it('never retries an error classified as permanent', async () => {
    const h = harness();
    let calls = 0;
    await expect(
      withRetry(async () => {
        calls++;
        throw fatal;
      }, policy, classify, h.deps),
    ).rejects.toBe(fatal);
    expect(calls).toBe(1);
    expect(h.waits).toEqual([]);
  });

  it('waits at least what the server asked for', async () => {
    const h = harness();
    let calls = 0;
    await withRetry(
      async () => (++calls < 2 ? Promise.reject(transient) : 'ok'),
      policy,
      () => ({ retry: true, afterMs: 3_000 }),
      h.deps,
    );
    expect(h.waits).toEqual([3_000]);
  });

  it('gives up rather than wait past the deadline', async () => {
    const h = harness();
    const err = await withRetry(
      async () => Promise.reject(transient),
      { ...policy, deadlineMs: 2_000 },
      () => ({ retry: true, afterMs: 5_000 }),
      h.deps,
    ).catch((e) => e);
    expect(err).toBeInstanceOf(RetryExhaustedError);
    expect((err as RetryExhaustedError).timedOut).toBe(true);
    expect(h.waits).toEqual([]);
  });

  it('aborts a slow attempt at the attempt timeout and retries it', async () => {
    let calls = 0;
    const v = await withRetry(
      (signal) =>
        ++calls === 1
          ? new Promise((_, reject) => signal.addEventListener('abort', () => reject(new Error('aborted'))))
          : Promise.resolve('ok'),
      { retries: 1, baseMs: 1, maxMs: 1, timeoutMs: 20, deadlineMs: 5_000 },
      () => ({ retry: false }), // a timeout is retried whatever the classifier says
    );
    expect(v).toBe('ok');
    expect(calls).toBe(2);
  });
});

describe('retryAfterMs', () => {
  it('reads seconds and HTTP dates', () => {
    expect(retryAfterMs('7')).toBe(7_000);
    expect(retryAfterMs(new Date(10_000).toUTCString(), 4_000)).toBe(6_000);
    expect(retryAfterMs(null)).toBeUndefined();
    expect(retryAfterMs('soon')).toBeUndefined();
  });
});
