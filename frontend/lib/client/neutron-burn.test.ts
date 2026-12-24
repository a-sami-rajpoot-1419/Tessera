import { describe, expect, it, vi } from 'vitest';
import { ApiClientError } from './api';
import { BURN_TIMEOUT_MS, REFUSED_CHECK_MS, settleBurn } from './burn-outcome';
import { txHash } from './neutron-burn';
import type { BurnStatus } from './types';

/** Runs a burn on a clock that moves only when the code waits. */
function run(broadcast: () => Promise<unknown>, status: (at: number) => BurnStatus | ApiClientError) {
  let t = 0;
  const outcome = settleBurn({
    broadcast,
    status: async () => {
      const s = status(t);
      if (s instanceof ApiClientError) throw s;
      return s;
    },
    sleep: async (ms) => void (t += ms),
    now: () => t,
  });
  return outcome.then((o) => ({ ...o, waited: t }));
}
const lost = () => Promise.reject(new ApiClientError('TIMEOUT', 'The server took too long to answer.', true));
const refusal = new ApiClientError('TX_REJECTED', 'account sequence mismatch', false);
const committed = { status: 'committed', height: 7, messageId: '0xabc' } as BurnStatus;
const pending = { status: 'pending' } as BurnStatus;

describe('settleBurn', () => {
  it('finds a burn that went through although the answer was lost', async () => {
    expect(await run(lost, (at) => (at > 6_000 ? committed : pending))).toMatchObject({ result: 'committed', messageId: '0xabc' });
  });

  it('never calls a burn unsent when it cannot know', async () => {
    const o = await run(lost, () => pending);
    expect(o.result).toBe('unknown');
    expect(o.waited).toBeGreaterThanOrEqual(BURN_TIMEOUT_MS);
  });

  it('believes a refusal only after looking for the transaction', async () => {
    const o = await run(() => Promise.reject(refusal), () => pending);
    expect(o).toMatchObject({ result: 'refused', error: refusal });
    expect(o.waited).toBeGreaterThanOrEqual(REFUSED_CHECK_MS);
    expect(await run(() => Promise.reject(refusal), () => committed)).toMatchObject({ result: 'committed' });
  });

  it('keeps looking through failed reads, and sends once', async () => {
    const send = vi.fn(async () => ({}));
    const o = await run(send, (at) => (at < 9_000 ? new ApiClientError('CHAIN_UNAVAILABLE', 'x', true) : ({ status: 'failed', height: 1, log: 'out of gas' } as BurnStatus)));
    expect(o).toMatchObject({ result: 'failed', log: 'out of gas' });
    expect(send).toHaveBeenCalledTimes(1);
  });
});

it('names a transaction as the chain does: SHA-256 of its bytes', () => {
  expect(txHash(btoa('abc'))).toBe('BA7816BF8F01CFEA414140DE5DAE2223B00361A396177A9CB410FF61F20015AD');
});
