import { ApiError } from './errors';

/** The furthest a list can be paged, so one request cannot make the index walk without end. */
export const MAX_OFFSET = 10_000;

export function offsetParam(url: URL): number {
  const raw = url.searchParams.get('offset');
  if (raw === null) return 0;
  const n = Number(raw);
  if (raw === '' || !Number.isInteger(n) || n < 0 || n > MAX_OFFSET) {
    throw new ApiError('BAD_REQUEST', `offset must be a whole number from 0 to ${MAX_OFFSET}.`);
  }
  return n;
}

export type PageRequest = { limit: number; offset: number };

/**
 * One page of a list made of indexed rows and at most `fresh` rows from above the index, which
 * may sort in anywhere. `skip` and `take` are what to read from the index (without the fresh
 * rows); `cut` picks the page out of both, sorted together. Every row skipped sorts before
 * position `offset` whatever the fresh rows do, so no page repeats or misses a row.
 */
export function pageWindow({ limit, offset }: PageRequest, fresh: number) {
  const skip = Math.max(0, offset - fresh);
  const start = offset - skip;
  return {
    skip,
    take: limit + fresh + 1,
    cut: <T>(sorted: T[]) => ({ items: sorted.slice(start, start + limit), hasMore: sorted.length > start + limit }),
  };
}
