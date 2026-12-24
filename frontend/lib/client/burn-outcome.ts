import { ApiClientError } from './api';
import type { BurnStatus } from './types';

/** How long to wait for the burn's block before handing over to the explorer. */
export const BURN_TIMEOUT_MS = 90_000;
/** How long a refused burn is still looked for: an earlier attempt may have reached the chain. */
export const REFUSED_CHECK_MS = 10_000;
const POLL_MS = 1_500;

export type BurnOutcome =
  | { result: 'committed'; messageId: string }
  | { result: 'failed'; log: string }
  /** The chain or the server refused it, and it is not on chain. */
  | { result: 'refused'; error: ApiClientError }
  /** It may still be included: sending another could burn twice. */
  | { result: 'unknown' };

type BurnIo = {
  broadcast: () => Promise<unknown>;
  status: () => Promise<BurnStatus>;
  sleep?: (ms: number) => Promise<void>;
  now?: () => number;
};

/**
 * Sends a signed burn once and finds out what became of it. A lost answer says nothing about
 * the burn, so only its transaction on chain does; an error answer is believed only after a
 * look for the transaction.
 */
export async function settleBurn({ broadcast, status, sleep = (ms) => new Promise((r) => setTimeout(r, ms)), now = Date.now }: BurnIo): Promise<BurnOutcome> {
  let refused: ApiClientError | null = null;
  try {
    await broadcast();
  } catch (err) {
    if (!(err instanceof ApiClientError)) throw err;
    // Over the rate limit, the request never reached the chain either.
    if (!err.retryable || err.code === 'RATE_LIMITED') refused = err;
  }
  const deadline = now() + (refused ? REFUSED_CHECK_MS : BURN_TIMEOUT_MS);
  while (now() < deadline) {
    await sleep(POLL_MS);
    let s: BurnStatus | null = null;
    try {
      s = await status();
    } catch (err) {
      // A failed status read is not a failed burn: keep looking until the deadline.
      if (!(err instanceof ApiClientError)) throw err;
    }
    if (s?.status === 'committed') return { result: 'committed', messageId: s.messageId };
    if (s?.status === 'failed') return { result: 'failed', log: s.log };
  }
  return refused ? { result: 'refused', error: refused } : { result: 'unknown' };
}
