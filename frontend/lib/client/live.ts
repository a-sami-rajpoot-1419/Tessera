'use client';

import { QueryClient, useQuery, useQueryClient, type Query } from '@tanstack/react-query';
import { ApiClientError, apiGet } from './api';

// Reading the API from the browser. The policy:
//   - a failed read is retried at most MAX_RETRIES times, and only when the server says the
//     failure is transient; Retry-After is honoured, otherwise full-jitter backoff;
//   - live data polls every `everyMs` while the tab is visible (hidden tabs do not poll);
//   - while it keeps failing the interval doubles up to MAX_POLL_MS, and polling stops
//     after GIVE_UP_MS of failure, leaving a "Try again" control;
//   - the last good data stays on screen with its age, never replaced by a made-up value.

export const MAX_RETRIES = 2;
export const MAX_RETRY_DELAY_MS = 30_000;
export const MAX_POLL_MS = 60_000;
export const GIVE_UP_MS = 10 * 60_000;

export function shouldRetry(failureCount: number, err: unknown): boolean {
  return err instanceof ApiClientError && err.retryable && failureCount < MAX_RETRIES;
}

/** Delay before retry `attempt` (0-based). `random` is injectable for tests. */
export function retryDelay(attempt: number, err: unknown, random: () => number = Math.random): number {
  if (err instanceof ApiClientError && err.retryAfter !== undefined) {
    return Math.min(err.retryAfter * 1000, MAX_RETRY_DELAY_MS);
  }
  return Math.floor(random() * Math.min(8_000, 1_000 * 2 ** attempt));
}

/**
 * The next poll, in ms, or false to stop. `failingSinceMs` is when the current run of
 * failures began (null while healthy); `failures` counts the failed polls in that run.
 */
export function nextPoll(everyMs: number, failingSinceMs: number | null, failures: number, nowMs: number): number | false {
  if (failingSinceMs === null) return everyMs;
  if (nowMs - failingSinceMs >= GIVE_UP_MS) return false;
  return Math.min(MAX_POLL_MS, everyMs * 2 ** failures);
}

export function makeQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: shouldRetry,
        retryDelay,
        staleTime: 2_000,
        refetchOnWindowFocus: true,
      },
    },
  });
}

export type Live<T> = {
  data: T | undefined;
  error: ApiClientError | null;
  /** When `data` was read, in ms since the epoch; 0 before the first success. */
  updatedAt: number;
  loading: boolean;
  /** `data` is another page of the same list, on screen until the one asked for arrives. */
  turning: boolean;
  /** Polling stopped after failing for GIVE_UP_MS. */
  gaveUp: boolean;
  retry: () => void;
};

function asClientError(err: unknown): ApiClientError | null {
  if (!err) return null;
  return err instanceof ApiClientError
    ? err
    : new ApiClientError('BAD_RESPONSE', 'Something went wrong while reading this.', true);
}

// The current run of failures per query, derived from react-query's own counters so it does
// not depend on how often refetchInterval is evaluated. A success ends the run.
type Run = { since: number; base: number };
type Tracked = { state: Pick<Query['state'], 'status' | 'dataUpdatedAt' | 'errorUpdatedAt' | 'errorUpdateCount'> };
const runs = new WeakMap<Tracked, Run>();

function failureRun(query: Tracked | undefined): { since: number; failures: number } | null {
  if (!query || query.state.status !== 'error') return null;
  const s = query.state;
  let run = runs.get(query);
  if (!run || s.dataUpdatedAt > run.since) {
    run = { since: s.errorUpdatedAt, base: s.errorUpdateCount - 1 };
    runs.set(query, run);
  }
  return { since: run.since, failures: s.errorUpdateCount - run.base };
}

/** Whether two paths differ only in which page of the list they ask for. */
export function sameList(a: string | null | undefined, b: string | null): boolean {
  if (!a || !b) return false;
  const bare = (path: string) => {
    const [route, search] = path.split('?');
    const q = new URLSearchParams(search);
    q.delete('limit');
    q.delete('offset');
    return `${route}?${q}`;
  };
  return bare(a) === bare(b);
}

/** Polls `path` every `everyMs` (0 = read once) with the policy above. */
export function useLive<T>(path: string | null, everyMs: number): Live<T> {
  const key = ['api', path];
  const q = useQuery<T, ApiClientError>({
    queryKey: key,
    queryFn: ({ signal }) => apiGet<T>(path as string, signal),
    enabled: path !== null,
    placeholderData: (previous, query) => (sameList(query?.queryKey[1] as string | null, path) ? previous : undefined),
    refetchInterval: everyMs
      ? (query) => {
          // Measured to the latest failure, so polling stops GIVE_UP_MS after the first one.
          const run = failureRun(query);
          return nextPoll(everyMs, run?.since ?? null, run?.failures ?? 0, query.state.errorUpdatedAt);
        }
      : false,
  });
  const query = useQueryClient().getQueryCache().find({ queryKey: key, exact: true });
  const run = failureRun(query);
  return {
    data: q.data,
    error: asClientError(q.error),
    updatedAt: q.dataUpdatedAt,
    loading: q.isPending && path !== null,
    turning: q.isPlaceholderData,
    gaveUp: run !== null && q.errorUpdatedAt - run.since >= GIVE_UP_MS,
    retry: () => {
      if (query) runs.delete(query);
      void q.refetch();
    },
  };
}
