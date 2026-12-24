import { createPublicClient, custom, defineChain, type Hash } from 'viem';
import { describe, expect, it } from 'vitest';
import { isKeplrRejection } from './keplr';
import { awaitTransaction, describeConnectError, outcomeOf } from './wallet';

const me = '0x70997970c51812dc3a010c7d01b50e0d17dc79c8';
const erc20 = '0x3c44cdddb6a900fa2b585dd299e03d12fa4293bc';
const SENT: Hash = `0x${'11'.repeat(32)}`;
const OTHER: Hash = `0x${'22'.repeat(32)}`;
const chain = defineChain({ id: 1, name: 'x', nativeCurrency: { name: 'E', symbol: 'E', decimals: 18 }, rpcUrls: { default: { http: [] } } });

/** A chain where the wallet's transaction was replaced by `mined`, which took its nonce. */
function chainWith(mined: { to: string; input: string; value: string }) {
  const tx = { type: '0x2', from: me, nonce: '0x5', gas: '0x5208', chainId: '0x1', r: '0x1', s: '0x1', v: '0x0', maxFeePerGas: '0x1', maxPriorityFeePerGas: '0x1' };
  const sent = { ...tx, hash: SENT, to: erc20, input: '0x095ea7b3', value: '0x0', blockNumber: null, blockHash: null, transactionIndex: null };
  const inBlock = { ...tx, ...mined, hash: OTHER, blockNumber: '0xa', blockHash: OTHER, transactionIndex: '0x0' };
  let head = 9;
  const request = async ({ method, params }: { method: string; params?: unknown[] }) => {
    switch (method) {
      case 'eth_blockNumber':
        return `0x${(head++).toString(16)}`;
      case 'eth_getTransactionByHash':
        return params?.[0] === SENT ? sent : inBlock;
      case 'eth_getTransactionCount':
        return '0x6';
      case 'eth_getTransactionReceipt':
        return params?.[0] === OTHER
          ? { transactionHash: OTHER, status: '0x1', blockNumber: '0xa', blockHash: OTHER, from: me, to: mined.to, logs: [], gasUsed: '0x1', cumulativeGasUsed: '0x1', effectiveGasPrice: '0x1', transactionIndex: '0x0', type: '0x2', contractAddress: null, logsBloom: '0x' }
          : null;
      case 'eth_getBlockByNumber':
        return { number: '0xa', hash: OTHER, transactions: [inBlock], timestamp: '0x1', gasLimit: '0x1', gasUsed: '0x1', difficulty: '0x0', size: '0x1', totalDifficulty: '0x0', baseFeePerGas: '0x1' };
      default:
        throw new Error(`unexpected ${method}`);
    }
  };
  return createPublicClient({ chain, transport: custom({ request }), pollingInterval: 5, cacheTime: 0 });
}
const after = async (mined: Parameters<typeof chainWith>[0]) => {
  const { receipt, replaced } = await awaitTransaction(chainWith(mined), SENT, 5_000);
  return outcomeOf(receipt, replaced);
};

describe('a transaction the visitor changed in their wallet', () => {
  it('is not a success when they cancelled it', async () => {
    expect(await after({ to: me, input: '0x', value: '0x0' })).toMatchObject({ step: 'failed', title: 'You cancelled the transaction', hash: OTHER });
  });

  it('is not a success when another took its place', async () => {
    expect(await after({ to: erc20, input: '0xdeadbeef', value: '0x0' })).toMatchObject({ step: 'failed', hash: OTHER });
  });

  it('is the same call when only its fee was raised, under the hash that was mined', async () => {
    expect(await after({ to: erc20, input: '0x095ea7b3', value: '0x0' })).toEqual({ step: 'confirmed', hash: OTHER });
  });
});

it('reports a revert as a failure', () => {
  expect(outcomeOf({ status: 'reverted', transactionHash: SENT }, null)).toMatchObject({ step: 'failed', title: expect.stringMatching(/reverted/) });
});

it('says what a wallet that did not connect needs', () => {
  expect(describeConnectError({ code: 4001 })).toMatch(/declined/);
  expect(describeConnectError({ code: -32002 })).toMatch(/already has a request/);
  expect(describeConnectError(new Error('locked'))).toMatch(/Unlock/);
});

it('takes only the visitor’s own refusal in Keplr for a cancellation', () => {
  for (const m of ['Request rejected', 'User rejected the request', 'User denied signature']) expect(isKeplrRejection(new Error(m)), m).toBe(true);
  for (const m of ['The node rejected the transaction', 'Permission denied by policy', 'context canceled']) expect(isKeplrRejection(new Error(m)), m).toBe(false);
});
