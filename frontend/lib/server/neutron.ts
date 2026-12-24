import 'server-only';
import { deployment } from './deployment';
import { ApiError } from './errors';
import { serverEnv } from './env';
import { log } from './log';
import { POLICIES, RetryExhaustedError, retryAfterMs, withRetry, type Classified } from './retry';

// Neutron reads over CometBFT JSON-RPC: chain status and CosmWasm smart queries
// (abci_query on /cosmwasm.wasm.v1.Query/SmartContractState). Each attempt goes to the next
// configured endpoint, so retries are also the fallback.

/** A transport failure worth retrying elsewhere: network error, timeout, 429 or 5xx. */
export class RpcUnavailableError extends Error {
  constructor(
    message: string,
    readonly afterMs?: number,
  ) {
    super(message);
    this.name = 'RpcUnavailableError';
  }
}

/** The contract or the node refused the query. Retrying returns the same answer. */
export class QueryError extends Error {
  constructor(
    message: string,
    readonly code: number,
    /** CometBFT's detail for a JSON-RPC error; `message` is only its generic class. */
    readonly data?: string,
  ) {
    super(message);
    this.name = 'QueryError';
  }
}

const classify = (err: unknown): Classified =>
  err instanceof RpcUnavailableError ? { retry: true, afterMs: err.afterMs } : { retry: false };

// Responses are small; anything larger is not a status or a query answer.
const MAX_RESPONSE_BYTES = 1 << 20;

async function rpc<T>(url: string, method: string, params: Record<string, unknown>, signal: AbortSignal): Promise<T> {
  let res: Response;
  let text: string;
  try {
    res = await fetch(url, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
      signal,
      cache: 'no-store',
    });
    // Inside the try: a connection can also drop halfway through the answer.
    text = await res.text();
  } catch (err) {
    throw new RpcUnavailableError(`neutron rpc ${method}: ${(err as Error).name}`);
  }
  if (res.status === 429 || res.status >= 500) {
    throw new RpcUnavailableError(`neutron rpc ${method}: HTTP ${res.status}`, retryAfterMs(res.headers.get('retry-after')));
  }
  if (text.length > MAX_RESPONSE_BYTES) throw new QueryError(`neutron rpc ${method}: response too large`, -1);
  let body: { result?: T; error?: { code: number; message: string; data?: string } };
  try {
    body = JSON.parse(text);
  } catch {
    throw new RpcUnavailableError(`neutron rpc ${method}: HTTP ${res.status}, not JSON`);
  }
  if (body.error) throw new QueryError(`neutron rpc ${method}: ${body.error.message}`, body.error.code, body.error.data);
  if (!res.ok || body.result === undefined) throw new RpcUnavailableError(`neutron rpc ${method}: HTTP ${res.status}`);
  return body.result;
}

let next = 0;

/** Runs op against the endpoints in turn, with the chain retry policy. */
async function withEndpoints<T>(op: (url: string, signal: AbortSignal) => Promise<T>): Promise<T> {
  const urls = serverEnv().neutronRpcUrls;
  const first = next++ % urls.length;
  let attempt = 0;
  try {
    return await withRetry((signal) => op(urls[(first + attempt++) % urls.length], signal), POLICIES.chain, classify);
  } catch (err) {
    if (err instanceof RetryExhaustedError) {
      log.warn('neutron rpc unavailable', { attempts: err.attempts, cause: (err.last as Error)?.message });
      throw new ApiError('CHAIN_UNAVAILABLE', `${(await deployment()).neutron.chain.name} is not answering right now.`, 15);
    }
    throw err;
  }
}

export type NeutronStatus = { chainId: string; height: number; time: string; catchingUp: boolean };

export async function neutronStatus(): Promise<NeutronStatus> {
  const r = await withEndpoints((url, signal) =>
    rpc<{
      node_info: { network: string };
      sync_info: { latest_block_height: string; latest_block_time: string; catching_up: boolean };
    }>(url, 'status', {}, signal),
  );
  return {
    chainId: r.node_info.network,
    height: Number(r.sync_info.latest_block_height),
    time: r.sync_info.latest_block_time,
    catchingUp: r.sync_info.catching_up,
  };
}

// ── protobuf for QuerySmartContractState{Request,Response} ──────────────────

function varint(n: number): number[] {
  const out: number[] = [];
  while (n > 0x7f) {
    out.push((n & 0x7f) | 0x80);
    n >>>= 7;
  }
  out.push(n);
  return out;
}

function field(tag: number, bytes: Uint8Array): number[] {
  return [(tag << 3) | 2, ...varint(bytes.length), ...bytes];
}

/** QuerySmartContractStateRequest{address: 1, query_data: 2}. */
export function encodeSmartQuery(contract: string, query: unknown): Uint8Array {
  const enc = new TextEncoder();
  return Uint8Array.from([...field(1, enc.encode(contract)), ...field(2, enc.encode(JSON.stringify(query)))]);
}

/** QuerySmartContractStateResponse{data: 1}. */
export function decodeSmartResponse(b: Uint8Array): Uint8Array {
  let i = 0;
  while (i < b.length) {
    const tag = b[i++];
    let len = 0;
    let shift = 0;
    for (;;) {
      if (i >= b.length) throw new Error('truncated protobuf');
      const c = b[i++];
      len |= (c & 0x7f) << shift;
      if (c < 0x80) break;
      shift += 7;
      if (shift > 28) throw new Error('protobuf length too large');
    }
    if ((tag & 7) !== 2 || i + len > b.length) throw new Error('unexpected protobuf field');
    if (tag >> 3 === 1) return b.subarray(i, i + len);
    i += len;
  }
  throw new Error('response has no data');
}

const toHex = (b: Uint8Array) => Buffer.from(b).toString('hex');

/** A CosmWasm smart query. A contract error is a QueryError. */
export async function smartQuery<T>(contract: string, query: unknown): Promise<T> {
  const data = toHex(encodeSmartQuery(contract, query));
  const r = await withEndpoints((url, signal) =>
    rpc<{ response: { code: number; log: string; value: string | null } }>(
      url,
      'abci_query',
      { path: '/cosmwasm.wasm.v1.Query/SmartContractState', data, prove: false },
      signal,
    ),
  );
  if (r.response.code !== 0) throw new QueryError(`contract query failed: ${r.response.log}`, r.response.code);
  const bytes = decodeSmartResponse(Buffer.from(r.response.value ?? '', 'base64'));
  return JSON.parse(new TextDecoder().decode(bytes)) as T;
}

// ── Proven queries and transactions ─────────────────────────────────────────

export type AbciResponse = {
  code: number;
  log: string;
  value: Uint8Array;
  height: number;
  proofOps: { type: string; key: Uint8Array; data: Uint8Array }[];
};

const b64 = (s: string | null | undefined) => new Uint8Array(Buffer.from(s ?? '', 'base64'));

/** An abci_query at `height` (0 = latest). A non-zero code is returned, not thrown. */
export async function abciQuery(path: string, data: Uint8Array, opts: { height?: number; prove?: boolean } = {}) {
  const r = await withEndpoints((url, signal) =>
    rpc<{
      response: {
        code: number;
        log: string;
        value: string | null;
        height: string;
        proofOps?: { ops: { type: string; key: string; data: string }[] } | null;
      };
    }>(
      url,
      'abci_query',
      { path, data: toHex(data), height: String(opts.height ?? 0), prove: opts.prove ?? false },
      signal,
    ),
  );
  const res = r.response;
  return {
    code: res.code,
    log: res.log,
    value: b64(res.value),
    height: Number(res.height),
    proofOps: (res.proofOps?.ops ?? []).map((o) => ({ type: o.type, key: b64(o.key), data: b64(o.data) })),
  } satisfies AbciResponse;
}

/** CometBFT's code for a transaction already in the node's cache: it was broadcast before. */
const TX_IN_CACHE = 19;

/** broadcast_tx_sync: the hash once the node accepted the tx into its mempool. */
export async function broadcastTxSync(tx: Uint8Array): Promise<{ code: number; log: string; hash: string }> {
  const r = await withEndpoints((url, signal) =>
    rpc<{ code: number; log: string; hash: string; codespace: string }>(
      url,
      'broadcast_tx_sync',
      { tx: Buffer.from(tx).toString('base64') },
      signal,
    ),
  );
  // A retry after a lost response finds the tx already there, which is success.
  const code = r.code === TX_IN_CACHE && r.codespace === 'sdk' ? 0 : r.code;
  return { code, log: r.log, hash: r.hash.toUpperCase() };
}

export type TxResult = {
  height: number;
  code: number;
  log: string;
  events: { type: string; attributes: { key: string; value: string }[] }[];
};

/** A committed transaction by hash, or null while it is not in a block (or not indexed yet). */
export async function txByHash(hashHex: string): Promise<TxResult | null> {
  try {
    const r = await withEndpoints((url, signal) =>
      rpc<{ height: string; tx_result: { code: number; log: string; events: TxResult['events'] } }>(
        url,
        'tx',
        { hash: Buffer.from(hashHex, 'hex').toString('base64'), prove: false },
        signal,
      ),
    );
    return { height: Number(r.height), code: r.tx_result.code, log: r.tx_result.log, events: r.tx_result.events ?? [] };
  } catch (err) {
    // CometBFT answers an unknown hash with a JSON-RPC "Internal error" whose data is
    // "tx (…) not found".
    if (err instanceof QueryError && /^tx \([0-9A-F]+\) not found$/i.test(err.data ?? '')) return null;
    throw err;
  }
}
