import { encodeAbiParameters, encodeEventTopics, getAbiItem, padHex, type Abi, type AbiEvent, type Hex, type Log } from 'viem';
import { describe, expect, it } from 'vitest';
import { BondManagerAbi } from '@/lib/abi/BondManager';
import { BridgeVaultAbi } from '@/lib/abi/BridgeVault';
import { TendermintLightClientAbi } from '@/lib/abi/TendermintLightClient';
import { TesseraInboxAbi } from '@/lib/abi/TesseraInbox';
import { TesseraOutboxAbi } from '@/lib/abi/TesseraOutbox';
import type { Deployment } from './manifest';
import { liveActivity, mergeActivity, overlayHeaders, overlaySlashes, type HeaderRow as ConsoleHeaderRow, type SlashRow } from './network';
import { headerProof, mergeHeaders, withLive, type HeaderRow, type MessageRow } from './tusdc';
import { decodeUnfinalized } from './unfinalized';

const addr = (n: number) => padHex(`0x${n.toString(16)}`, { size: 20 });
const word = (n: number) => padHex(`0x${n.toString(16)}`, { size: 32 });
const contracts = {
  tusdc: addr(1),
  tendermint_light_client: addr(2),
  bond_manager: addr(3),
  outbox: addr(4),
  inbox: addr(5),
  bridge_vault: addr(6),
} as unknown as Deployment['sepolia']['contracts'];

type RawLog = Log<bigint, number, false>;

function event(abi: Abi, address: Hex, eventName: string, args: Record<string, unknown>, block: number): RawLog {
  const item = getAbiItem({ abi, name: eventName }) as AbiEvent;
  const plain = item.inputs.filter((i) => !i.indexed);
  return {
    address,
    topics: encodeEventTopics({ abi, eventName, args }) as RawLog['topics'],
    data: encodeAbiParameters(plain, plain.map((i) => args[i.name!])),
    blockNumber: BigInt(block),
    blockHash: word(block),
    transactionHash: word(1000 + block),
    logIndex: 0,
    transactionIndex: 0,
    removed: false,
  };
}

const lc = (name: string, args: Record<string, unknown>, block: number) =>
  event(TendermintLightClientAbi as Abi, contracts.tendermint_light_client as Hex, name, args, block);
const submitted = (id: Hex, height: number, block: number) =>
  lc('HeaderSubmitted', { pendingId: id, height: BigInt(height), submitter: addr(9), trustedHeight: 1n, headerHash: word(1), appHash: word(2), deadline: BigInt(block + 60) }, block);
const finalized = (id: Hex, height: number, block: number) => lc('HeaderFinalized', { pendingId: id, height: BigInt(height), appHash: word(2) }, block);
const executed = (id: Hex, block: number) => event(TesseraInboxAbi as Abi, contracts.inbox as Hex, 'MessageExecuted', { id, executor: addr(10) }, block);
const recovered = (height: number, block: number) => lc('Recovered', { height: BigInt(height), appHash: word(2) }, block);
// One second per block keeps the expected times readable.
const decode = (...logs: RawLog[]) => decodeUnfinalized(logs, contracts, (l) => new Date(Number(l.blockNumber) * 1000));

const ID = word(77);
const burn: MessageRow = {
  id: ID,
  src_chain: 'neutron',
  dst_chain: 'sepolia',
  nonce: '0',
  sender: addr(20),
  recipient: addr(21),
  amount: '100',
  fee: '1',
  sent_tx: word(5),
  sent_block: '50',
  sent_block_time: new Date(100_000),
  executed_tx: null,
  executed_block: null,
  executed_block_time: null,
  executor: null,
  stage: 'sent',
  latency_seconds: null,
};
const indexed = (over: Partial<HeaderRow> = {}): HeaderRow => ({
  pending_id: word(30),
  height: '51',
  submitter: addr(9),
  status: 'pending',
  superseded: false,
  deadline: new Date(170_000),
  submitted_tx: word(6),
  submitted_block_time: new Date(110_000),
  resolved_tx: null,
  resolved_block: null,
  resolved_block_time: null,
  ...over,
});

describe('decodeUnfinalized', () => {
  it('reads a lock with its sender, recipient, amount and fee', () => {
    const recipient = addr(0xabc);
    const payload = encodeAbiParameters(
      [{ type: 'uint8' }, { type: 'bytes32' }, { type: 'uint256' }, { type: 'uint256' }],
      [20, padHex(recipient, { size: 32, dir: 'right' }), 500n, 5n],
    );
    const message = {
      version: 1,
      srcDomain: word(1),
      srcApp: padHex(contracts.bridge_vault as Hex, { size: 32 }),
      nonce: 3n,
      dstDomain: word(2),
      dstApp: word(3),
      payload,
    };
    const live = decode(
      event(TesseraOutboxAbi as Abi, contracts.outbox as Hex, 'MessageSent', { id: ID, message }, 200),
      event(BridgeVaultAbi as Abi, contracts.bridge_vault as Hex, 'Locked', { id: ID, sender: addr(8), amount: 500n, fee: 5n }, 200),
    );
    expect(live.sent.get(ID)).toEqual({
      id: ID, nonce: '3', sender: addr(8), recipient, amount: '500', fee: '5', tx: word(1200), block: 200, at: new Date(200_000),
    });
  });

  it('ignores the same events from any other contract', () => {
    const fake = { ...executed(ID, 200), address: addr(99) };
    expect(decode(fake).executed.size).toBe(0);
  });
});

describe('a burn brought up to the newest Sepolia block', () => {
  it('is executed, but not final, once the inbox says so', () => {
    const m = withLive(burn, decode(executed(ID, 220)));
    expect(m).toMatchObject({ stage: 'executed', executor: addr(10), latency_seconds: '120', executed_unfinalized: true });
  });

  it('stays as indexed without live events, or when the index already has the delivery', () => {
    expect(withLive(burn, null)).toBe(burn);
    const done = { ...burn, stage: 'executed' as const };
    expect(withLive(done, decode(executed(ID, 220)))).toBe(done);
    expect(withLive(burn, decode(executed(word(78), 220))).stage).toBe('sent');
  });

  it('is provable only against a finalized header above the burn', () => {
    const h = word(31);
    expect(withLive(burn, decode(submitted(h, 51, 110))).stage).toBe('sent');
    expect(withLive(burn, decode(submitted(h, 51, 110), finalized(h, 51, 170))).stage).toBe('provable');
    expect(withLive(burn, decode(submitted(h, 50, 110), finalized(h, 50, 170))).stage).toBe('sent');
    // Submitted below the index, finalized above it.
    expect(withLive(burn, decode(finalized(word(30), 51, 170))).stage).toBe('provable');
  });

  it('follows a client recovery', () => {
    const h = word(31);
    const before = [submitted(h, 51, 110), finalized(h, 51, 170)];
    expect(withLive(burn, decode(...before, recovered(40, 180))).stage).toBe('sent');
    expect(withLive({ ...burn, stage: 'provable' }, decode(recovered(40, 180))).stage).toBe('sent');
    expect(withLive(burn, decode(recovered(60, 180))).stage).toBe('provable');
    const h2 = word(32);
    expect(withLive(burn, decode(recovered(40, 180), submitted(h2, 55, 190), finalized(h2, 55, 250))).stage).toBe('provable');
  });
});

describe('the header shown for a burn', () => {
  const proof = (rows: HeaderRow[], live: ReturnType<typeof decode> | null, m = burn) => headerProof(mergeHeaders(rows, live, 50), m);

  it('comes from Sepolia when the index has none', () => {
    const h = word(31);
    expect(proof([], decode(submitted(h, 51, 110)))).toMatchObject({ height: 51, status: 'pending', finalized: null, submitter: addr(9) });
    expect(proof([], decode(submitted(h, 51, 110), finalized(h, 51, 170)))).toMatchObject({ status: 'finalized', finalized: { tx: word(1170) } });
    expect(proof([], decode(submitted(h, 50, 110)))).toBeNull();
  });

  it('updates an indexed pending header, and drops a rejected one', () => {
    expect(proof([indexed()], decode(finalized(word(30), 51, 170)))).toMatchObject({ status: 'finalized', finalized: { tx: word(1170) } });
    const rejected = lc('HeaderRejected', { pendingId: word(30), index: 0n, challenger: addr(11) }, 120);
    expect(proof([indexed()], decode(rejected))).toBeNull();
    const h = word(31);
    expect(proof([], decode(submitted(h, 51, 110), lc('HeaderRejected', { pendingId: h, index: 0n, challenger: addr(11) }, 120)))).toBeNull();
  });

  it('keeps a header from before a recovery only for transfers it delivered', () => {
    const row = indexed({ status: 'finalized', resolved_tx: word(7), resolved_block: '170', resolved_block_time: new Date(170_000) });
    const live = decode(recovered(40, 230));
    expect(proof([row], live)).toBeNull();
    expect(proof([row], live, { ...burn, stage: 'executed', executed_block: '220' })).toMatchObject({ height: 51 });
  });
});

// The network console: headers, slashes and a relayer's activity brought up to Sepolia's
// newest block.
describe('the console', () => {
  const RELAYER = addr(9);
  const WATCHER = addr(11);
  const rejected = (id: Hex, block: number) => lc('HeaderRejected', { pendingId: id, index: 2n, challenger: WATCHER }, block);
  const bond = (name: string, args: Record<string, unknown>, block: number) =>
    event(BondManagerAbi as Abi, contracts.bond_manager as Hex, name, args, block);
  const slashed = (block: number) => bond('Slashed', { relayer: RELAYER, challenger: WATCHER, reward: 5n, burned: 5n }, block);
  const row = (over: Partial<ConsoleHeaderRow> = {}): ConsoleHeaderRow => ({
    pending_id: word(30),
    height: '51',
    trusted_height: '1',
    submitter: RELAYER,
    deadline: new Date(170_000),
    status: 'pending',
    challenger: null,
    challenged_index: null,
    submitted_tx: word(6),
    submitted_block_time: new Date(110_000),
    resolved_tx: null,
    resolved_block_time: null,
    ...over,
  });
  const forged = word(31);

  it('lists a header submitted above the index, with how it ended', () => {
    const [h, old] = overlayHeaders([row()], decode(submitted(forged, 60, 200), rejected(forged, 201), slashed(201)), null, 10);
    expect(h).toMatchObject({
      pendingId: forged, height: 60, trustedHeight: 1, status: 'rejected', challenger: WATCHER, challengedIndex: 2,
      submittedTx: word(1200), resolvedTx: word(1201), final: false,
    });
    expect(old).toMatchObject({ pendingId: word(30), status: 'pending', final: true });
  });

  it('filters by the status a header has now, not the indexed one', () => {
    const live = decode(finalized(word(30), 51, 171));
    expect(overlayHeaders([row()], live, 'pending', 10)).toEqual([]);
    expect(overlayHeaders([row()], live, 'finalized', 10)).toMatchObject([{ status: 'finalized', resolvedTx: word(1171), final: false }]);
    expect(overlayHeaders([row()], null, 'pending', 10)).toMatchObject([{ status: 'pending', final: true }]);
  });

  it('lists a header once when it was indexed after the overlay was read', () => {
    const live = decode(submitted(word(30), 51, 110), finalized(word(30), 51, 171));
    expect(overlayHeaders([row()], live, null, 10)).toMatchObject([{ status: 'finalized' }]);
    expect(overlayHeaders([row({ status: 'finalized', resolved_tx: word(7) })], live, null, 10)).toMatchObject([{ resolvedTx: word(7), final: true }]);
  });

  it('keeps discarded and conflicting headers apart from rejected ones', () => {
    const live = decode(
      submitted(word(32), 60, 200), lc('HeaderDiscarded', { pendingId: word(32) }, 262),
      submitted(word(33), 61, 210), lc('Misbehaviour', { pendingId: word(33), height: 61n }, 272),
    );
    expect(overlayHeaders([], live, null, 10).map((h) => h.status)).toEqual(['misbehaviour', 'discarded']);
  });

  it('puts new slashes first, with their header, and counts none twice', () => {
    const old: SlashRow = { tx: word(1201), block: '201', block_time: new Date(201_000), relayer: RELAYER, challenger: WATCHER, reward: '5', burned: '5', height: '60' };
    const live = decode(rejected(word(30), 201), slashed(201));
    const list = overlaySlashes([old, { ...old, tx: word(8), block: '100' }], live, new Map([[word(30), 51]]), 10);
    expect(list).toMatchObject([
      { tx: word(1201), headerHeight: 51, rewardWei: '5', burnedWei: '5', final: false },
      { tx: word(8), headerHeight: 60, final: true },
    ]);
    expect(list).toHaveLength(2);
  });

  it('adds what a relayer just did, and updates the headers it submitted earlier', () => {
    const live = decode(submitted(forged, 60, 200), bond('Locked', { relayer: RELAYER, amount: 10n }, 200), rejected(forged, 201), slashed(201), executed(ID, 202));
    const mine = liveActivity(live, RELAYER, [], []);
    expect(mine.map((a) => a.kind)).toEqual(['header_submitted', 'bond_locked', 'bond_slashed']);
    expect(liveActivity(live, WATCHER, [], [])).toMatchObject([{ kind: 'challenge_won', detail: { height: 60, index: 2 } }]);
    expect(liveActivity(live, addr(10), [], [{ id: ID, amount: '100', fee: '1' }])).toMatchObject([{ kind: 'message_executed', detail: { amount: '100', fee: '1' } }]);

    const past = { kind: 'header_submitted', chain: 'sepolia', block: '110', block_time: new Date(110_000), tx: word(6), detail: { height: 51, status: 'pending' } };
    const later = decode(finalized(word(30), 51, 171));
    const headers = [{ pending_id: word(30), height: '51', submitted_tx: word(6) }];
    expect(mergeActivity([past], later, headers, [], 10)).toMatchObject([{ detail: { height: 51, status: 'finalized' }, final: true }]);
    expect(mergeActivity([past], live, [], mine, 10).map((a) => a.kind)).toEqual(['bond_slashed', 'header_submitted', 'bond_locked', 'header_submitted']);
  });
});
