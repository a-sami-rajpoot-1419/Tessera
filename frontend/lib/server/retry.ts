// Bounded retry with full jitter. Every call has a per-attempt timeout, a retry cap and an
// overall deadline, so a failing dependency costs at most `deadlineMs` and is never retried
// forever. Only errors the caller classifies as transient are retried.

export type RetryPolicy = {
  retries: number; // extra attempts after the first
  baseMs: number; // first backoff ceiling; doubles per attempt
  maxMs: number; // backoff ceiling
  timeoutMs: number; // one attempt
  deadlineMs: number; // all attempts and waits together
};

// Server-side budgets. A visitor's request waits on these, so they are much shorter than the
// browser's own polling policy (which backs off to a minute and stops after ten).
export const POLICIES = {
  chain: { retries: 2, baseMs: 250, maxMs: 1_000, timeoutMs: 5_000, deadlineMs: 10_000 },
  index: { retries: 2, baseMs: 200, maxMs: 800, timeoutMs: 4_000, deadlineMs: 8_000 },
} as const satisfies Record<string, RetryPolicy>;

/** The last error after the retries or the deadline ran out. */
export class RetryExhaustedError extends Error {
  constructor(
    readonly attempts: number,
    readonly last: unknown,
    readonly timedOut: boolean,
  ) {
    super(`gave up after ${attempts} attempt(s)${timedOut ? ' (deadline)' : ''}`, { cause: last });
    this.name = 'RetryExhaustedError';
  }
}

/** A transient error may say how long to wait (a 429's Retry-After, in ms). */
export type Classified = { retry: boolean; afterMs?: number };

export type RetryDeps = {
  sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
  random?: () => number;
  now?: () => number;
};

const defaultSleep = (ms: number, signal?: AbortSignal) =>
  new Promise<void>((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason);
    const t = setTimeout(resolve, ms);
    signal?.addEventListener(
      'abort',
      () => {
        clearTimeout(t);
        reject(signal.reason);
      },
      { once: true },
    );
  });

export async function withRetry<T>(
  op: (signal: AbortSignal) => Promise<T>,
  policy: RetryPolicy,
  classify: (err: unknown) => Classified,
  deps: RetryDeps & { signal?: AbortSignal } = {},
): Promise<T> {
  const sleep = deps.sleep ?? defaultSleep;
  const random = deps.random ?? Math.random;
  const now = deps.now ?? Date.now;
  const start = now();
  let last: unknown;
  for (let attempt = 0; attempt <= policy.retries; attempt++) {
    const remaining = policy.deadlineMs - (now() - start);
    if (remaining <= 0) throw new RetryExhaustedError(attempt, last, true);
    const timeout = AbortSignal.timeout(Math.min(policy.timeoutMs, remaining));
    const signal = deps.signal ? AbortSignal.any([deps.signal, timeout]) : timeout;
    try {
      return await op(signal);
    } catch (err) {
      if (deps.signal?.aborted) throw err; // the caller gave up; not ours to retry
      last = err;
      const c = timeout.aborted ? { retry: true } : classify(err);
      if (!c.retry) throw err;
      if (attempt === policy.retries) break;
      const ceiling = Math.min(policy.maxMs, policy.baseMs * 2 ** attempt);
      const wait = Math.max(c.afterMs ?? 0, Math.floor(random() * ceiling));
      if (now() - start + wait >= policy.deadlineMs) throw new RetryExhaustedError(attempt + 1, last, true);
      await sleep(wait, deps.signal);
    }
  }
  throw new RetryExhaustedError(policy.retries + 1, last, false);
}

/** Parses a Retry-After header (seconds or an HTTP date) to milliseconds. */
export function retryAfterMs(header: string | null, now = Date.now()): number | undefined {
  if (!header) return undefined;
  const secs = Number(header);
  if (Number.isFinite(secs) && secs >= 0) return secs * 1000;
  const at = Date.parse(header);
  return Number.isNaN(at) ? undefined : Math.max(0, at - now);
}
