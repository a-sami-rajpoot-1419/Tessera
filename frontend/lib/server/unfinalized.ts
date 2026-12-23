import 'server-only';
import { decodeAbiParameters, isAddressEqual, parseEventLogs, slice, type Address, type Hex, type Log } from 'viem';
import { BridgeVaultAbi } from '@/lib/abi/BridgeVault';
import { TendermintLightClientAbi } from '@/lib/abi/TendermintLightClient';
import { TesseraInboxAbi } from '@/lib/abi/TesseraInbox';
import { TesseraOutboxAbi } from '@/lib/abi/TesseraOutbox';
import { query } from './db';
import { deployment } from './deployment';
import { log } from './log';
import type { Deployment } from './manifest';
import { chainRead, sepolia } from './sepolia';

// The index holds Sepolia only up to its finalized block, so a reorg can never make it wrong,
// but a transfer would show its last stage about two epochs late. This reads the bridge's
// events above the index straight from the chain. Nothing here is stored: each read starts
// from the chain again, so an event that a reorg drops disappears with the next one.

/** Blocks read above the index at most; finality normally trails the head by under 100. */
const MAX_BLOCKS = 1_000n;
/** One read serves every request for this long. */
const REUSE_MS = 3_000;
/** A visitor's request waits at most this long; without an answer it shows the index alone. */
const DEADLINE_MS = 4_000;

type At = { tx: Hex; block: number; at: Date };
export type LiveMessage = At & {
  id: Hex;
  nonce: string;
  sender: string | null;
  recipient: string;
  amount: string;
  fee: string;
};
export type LiveHeader = {
  height: number;
  submitter: string;
  deadline: Date;
  submitted: At;
  status: 'pending' | 'finalized';
  resolved: At | null;
};
export type Unfinalized = {
  sent: Map<string, LiveMessage>;
  executed: Map<string, At & { executor: string }>;
  /** Headers submitted above the index and not rejected or discarded, by pending ID. */
  headers: Map<string, LiveHeader>;
  /** What happened above the index to a header submitted below it. */
  resolved: Map<string, { status: 'finalized'; height: number; resolved: At } | { status: 'dropped' }>;
  /** A client recovery above the index: it dropped every earlier header and state. */
  recovered: { block: number; height: number } | null;
};

type Contracts = Deployment['sepolia']['contracts'];

/** Decodes the bridge's logs, in chain order. `time` gives a block's timestamp. */
export function decodeUnfinalized(logs: Log<bigint, number, false>[], c: Contracts, time: (l: Log<bigint, number, false>) => Date): Unfinalized {
  const of = (address: string) => logs.filter((l) => isAddressEqual(l.address, address as Address));
  const at = (l: Log<bigint, number, false>): At => ({ tx: l.transactionHash, block: Number(l.blockNumber), at: time(l) });
  const out: Unfinalized = { sent: new Map(), executed: new Map(), headers: new Map(), resolved: new Map(), recovered: null };

  // The vault's Locked event names the sender of a transfer; MessageSent does not.
  const senders = new Map(
    parseEventLogs({ abi: BridgeVaultAbi, eventName: 'Locked', logs: of(c.bridge_vault) }).map((l) => [l.args.id, l.args.sender.toLowerCase()]),
  );
  for (const l of parseEventLogs({ abi: TesseraOutboxAbi, eventName: 'MessageSent', logs: of(c.outbox) })) {
    const m = l.args.message;
    if (BigInt(m.srcApp) !== BigInt(c.bridge_vault)) continue;
    // TusdcPayload.sol: recipientLength, recipient (left-aligned), amount, fee.
    const [length, recipient, amount, fee] = decodeAbiParameters(
      [{ type: 'uint8' }, { type: 'bytes32' }, { type: 'uint256' }, { type: 'uint256' }],
      m.payload,
    );
    out.sent.set(l.args.id, {
      ...at(l),
      id: l.args.id,
      nonce: m.nonce.toString(),
      sender: senders.get(l.args.id) ?? null,
      recipient: slice(recipient, 0, length),
      amount: amount.toString(),
      fee: fee.toString(),
    });
  }
  for (const l of parseEventLogs({ abi: TesseraInboxAbi, eventName: 'MessageExecuted', logs: of(c.inbox) })) {
    out.executed.set(l.args.id, { ...at(l), executor: l.args.executor.toLowerCase() });
  }
  for (const l of parseEventLogs({ abi: TendermintLightClientAbi, logs: of(c.tendermint_light_client) })) {
    switch (l.eventName) {
      case 'HeaderSubmitted':
        out.headers.set(l.args.pendingId, {
          height: Number(l.args.height),
          submitter: l.args.submitter.toLowerCase(),
          deadline: new Date(Number(l.args.deadline) * 1000),
          submitted: at(l),
          status: 'pending',
          resolved: null,
        });
        break;
      case 'HeaderFinalized': {
        const h = out.headers.get(l.args.pendingId);
        if (h) Object.assign(h, { status: 'finalized', resolved: at(l) });
        else out.resolved.set(l.args.pendingId, { status: 'finalized', height: Number(l.args.height), resolved: at(l) });
        break;
      }
      case 'HeaderRejected':
      case 'HeaderDiscarded':
      case 'Misbehaviour':
        if (!out.headers.delete(l.args.pendingId)) out.resolved.set(l.args.pendingId, { status: 'dropped' });
        break;
      case 'Recovered':
        out.recovered = { block: Number(l.blockNumber), height: Number(l.args.height) };
        break;
    }
  }
  return out;
}

async function read(): Promise<Unfinalized | null> {
  const dep = await deployment();
  const [cursor] = await query<{ block: string }>(
    (db) => db`select block from public.indexer_cursors where stream = 'events' and chain = 'sepolia'`,
  );
  if (!cursor) return null;
  const c = dep.sepolia.contracts;
  const client = sepolia(dep);
  const from = BigInt(cursor.block) + 1n;
  return chainRead(
    'unfinalized events',
    async () => {
      const head = await client.getBlockNumber({ cacheTime: 0 });
      if (head - from >= MAX_BLOCKS) {
        log.warn('index too far behind to read the rest from sepolia', { from: from.toString(), head: head.toString() });
        return null;
      }
      const logs =
        from > head
          ? []
          : await client.getLogs({ address: [c.outbox, c.inbox, c.bridge_vault, c.tendermint_light_client] as Address[], fromBlock: from, toBlock: 'latest' });
      // Most nodes put the block time in the log; ask for the blocks of those that do not.
      const missing = [...new Set(logs.filter((l) => l.blockTimestamp == null).map((l) => l.blockHash))];
      const blocks = await Promise.all(missing.map((blockHash) => client.getBlock({ blockHash })));
      const times = new Map(blocks.map((b) => [b.hash, b.timestamp]));
      return decodeUnfinalized(logs, c, (l) => new Date(Number(l.blockTimestamp ?? times.get(l.blockHash)) * 1000));
    },
    DEADLINE_MS,
  );
}

let last: { at: number; value: Promise<Unfinalized | null> } | undefined;

/**
 * The bridge's Sepolia events above the index, or null when they cannot be read, so that
 * the caller falls back to the index and says so. Await it before querying the index: rows
 * indexed in between then show up twice, where the index wins, and never go missing.
 */
export function unfinalized(): Promise<Unfinalized | null> {
  if (last && Date.now() - last.at < REUSE_MS) return last.value;
  const value = read().catch((err: unknown) => {
    log.warn('showing the index alone', { cause: (err as Error)?.message?.split('\n')[0] });
    return null;
  });
  last = { at: Date.now(), value };
  return value;
}
