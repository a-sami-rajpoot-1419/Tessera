import 'server-only';
import { BaseError, createPublicClient, defineChain, fallback, http, type PublicClient } from 'viem';
import { ApiError } from './errors';
import { serverEnv } from './env';
import { log } from './log';
import type { Deployment } from './manifest';
import { POLICIES } from './retry';

// Sepolia reads through viem: one http transport per configured endpoint behind fallback(),
// which moves to the next endpoint on a transport error and honours Retry-After. A revert is
// not retried; for a read it means a wrong address or ABI, so it is logged as a bug.

let client: PublicClient | undefined;

export function sepolia(dep: Deployment): PublicClient {
  if (client) return client;
  const { sepoliaRpcUrls } = serverEnv();
  const chain = defineChain({
    id: dep.sepolia.chain_id,
    name: dep.sepolia.chain_id === 11155111 ? 'Sepolia' : `EVM ${dep.sepolia.chain_id}`,
    nativeCurrency: { name: 'Ether', symbol: 'ETH', decimals: 18 },
    rpcUrls: { default: { http: sepoliaRpcUrls } },
  });
  client = createPublicClient({
    chain,
    transport: fallback(
      sepoliaRpcUrls.map((u) => http(u, { timeout: POLICIES.chain.timeoutMs, retryCount: 0 })),
      { retryCount: POLICIES.chain.retries, retryDelay: POLICIES.chain.baseMs },
    ),
  });
  return client;
}

const timeoutAfter = (ms: number) =>
  new Promise<never>((_, reject) => setTimeout(() => reject(new Error('deadline')), ms).unref?.());

/** Runs a Sepolia read with the chain deadline; failures become typed API errors. */
export async function chainRead<T>(what: string, op: () => Promise<T>, deadlineMs: number = POLICIES.chain.deadlineMs): Promise<T> {
  try {
    return await Promise.race([op(), timeoutAfter(deadlineMs)]);
  } catch (err) {
    if (err instanceof BaseError) {
      const reverted = err.walk((e) => (e as BaseError).name === 'ContractFunctionRevertedError');
      if (reverted) {
        log.error('sepolia read reverted', err, { what });
        throw new ApiError('INTERNAL', 'A contract read failed unexpectedly.');
      }
    }
    log.warn('sepolia unavailable', { what, cause: (err as Error)?.message?.split('\n')[0] });
    throw new ApiError('CHAIN_UNAVAILABLE', 'Sepolia is not answering right now.', 15);
  }
}
