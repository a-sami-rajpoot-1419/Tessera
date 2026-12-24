import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('./env', () => ({ serverEnv: () => ({ neutronRpcUrls: ['http://neutron-rpc.test'] }) }));

const { txByHash } = await import('./neutron');

// Answers of CometBFT v0.38's /tx, as the devnet node gives them.
function answer(body: unknown) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status: 200 })));
}

afterEach(() => vi.unstubAllGlobals());

const HASH = '0630B35E5702EC26B1BF4634B83C830224497D5DB49FF14EC601CF0441811448';

describe('txByHash', () => {
  it('reads an unknown hash as not found: the detail is in error.data, not error.message', async () => {
    answer({ jsonrpc: '2.0', id: -1, error: { code: -32603, message: 'Internal error', data: `tx (${HASH}) not found` } });
    await expect(txByHash(HASH)).resolves.toBeNull();
  });

  it('does not take any other internal error for a pending transaction', async () => {
    answer({ jsonrpc: '2.0', id: -1, error: { code: -32603, message: 'Internal error', data: 'tx indexing is disabled' } });
    await expect(txByHash(HASH)).rejects.toThrow(/Internal error/);
  });

  it('returns a committed result', async () => {
    answer({ jsonrpc: '2.0', id: -1, result: { height: '38429', tx_result: { code: 0, log: '', events: [] } } });
    await expect(txByHash(HASH)).resolves.toEqual({ height: 38429, code: 0, log: '', events: [] });
  });

  it('asks again when the connection drops halfway through an answer', async () => {
    const torn = new Response(new ReadableStream({ start: (c) => c.error(new TypeError('terminated')) }), { status: 200 });
    const whole = new Response(JSON.stringify({ jsonrpc: '2.0', id: -1, result: { height: '7', tx_result: { code: 0, log: '', events: [] } } }));
    const fetcher = vi.fn().mockResolvedValueOnce(torn).mockResolvedValueOnce(whole);
    vi.stubGlobal('fetch', fetcher);
    await expect(txByHash(HASH)).resolves.toMatchObject({ height: 7 });
    expect(fetcher).toHaveBeenCalledTimes(2);
  });
});
