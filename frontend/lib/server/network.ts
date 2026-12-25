import 'server-only';
import type { Address } from 'viem';
import { BondManagerAbi } from '@/lib/abi/BondManager';
import { TendermintLightClientAbi } from '@/lib/abi/TendermintLightClient';
import { query } from './db';
import { deployment, deploymentStart } from './deployment';
import type { Deployment } from './manifest';
import { neutronStatus, smartQuery } from './neutron';
import { pageWindow, type PageRequest } from './paging';
import { chainRead, sepolia } from './sepolia';
import { resolutionOf, unfinalized, type LiveBondEvent, type LiveHeader, type Unfinalized } from './unfinalized';

// The relayer network's state: contract parameters and heads from the chains, history from
// the index and, above it, from Sepolia's newest blocks (unfinalized.ts). Every figure carries
// where it came from. Rows the overlay knows are left out of the index's counts and added from
// the overlay, so none is counted twice whenever the indexer catches up between the two reads.

/** A relayer counts as online while its last accepted report is this recent. */
export const ONLINE_WITHIN_S = 120;

/** The most rows the index's list functions return. */
export const INDEX_PAGE = 200;

export async function networkParams(dep: Deployment) {
  const c = sepolia(dep);
  const lc = { address: dep.sepolia.contracts.tendermint_light_client, abi: TendermintLightClientAbi } as const;
  const bm = { address: dep.sepolia.contracts.bond_manager, abi: BondManagerAbi } as const;
  const [challengeWindow, trustingPeriod, frozen, latestHeight, minBond, withdrawalDelay, totalBalance, totalBurned] =
    await chainRead('network params', () =>
      Promise.all([
        c.readContract({ ...lc, functionName: 'challengeWindow' }),
        c.readContract({ ...lc, functionName: 'trustingPeriod' }),
        c.readContract({ ...lc, functionName: 'frozen' }),
        c.readContract({ ...lc, functionName: 'latestHeight' }),
        c.readContract({ ...bm, functionName: 'minBond' }),
        c.readContract({ ...bm, functionName: 'withdrawalDelay' }),
        c.readContract({ ...bm, functionName: 'totalBalance' }),
        c.readContract({ ...bm, functionName: 'totalBurned' }),
      ]),
    );
  return {
    source: 'sepolia',
    lightClient: {
      challengeWindowSeconds: Number(challengeWindow),
      trustingPeriodSeconds: Number(trustingPeriod),
      frozen,
      latestHeight: Number(latestHeight),
    },
    bonds: {
      minBondWei: minBond,
      withdrawalDelaySeconds: Number(withdrawalDelay),
      totalBondedWei: totalBalance,
      totalBurnedWei: totalBurned,
    },
  };
}

/** Where history comes from, for the `source` fields. */
const historySource = (live: Unfinalized | null) => (live ? 'index, and sepolia blocks above it' : 'index');

const sum = (xs: bigint[]) => xs.reduce((a, b) => a + b, 0n);
const slashesIn = (live: Unfinalized | null) => (live?.bonds ?? []).filter((b) => b.kind === 'slashed');

type HeaderCounts = { pending: string; finalized: string; rejected: string; latest_finalized: string | null };
type SlashTotals = { slashes: string; reward_wei: string; burned_wei: string };
type Cursor = { chain: string; block: string; updated_at: Date };

export async function networkOverview() {
  const [dep, live, start] = await Promise.all([deployment(), unfinalized(), deploymentStart()]);
  const liveHeaders = [...(live?.headers.entries() ?? []), ...(live?.resolved.entries() ?? [])];
  const liveSlashes = slashesIn(live);
  const [params, heads, ethLightClient, headers, relayers, slashes, cursors] = await Promise.all([
    networkParams(dep),
    chainHeads(dep),
    ethLightClientState(dep),
    query<HeaderCounts>(
      (db) => db`select count(*) filter (where status = 'pending')   as pending,
                       count(*) filter (where status = 'finalized') as finalized,
                       count(*) filter (where status = 'rejected')  as rejected,
                       max(height) filter (where status = 'finalized') as latest_finalized
                  from public.tm_headers
                 where submitted_block >= ${start.sepolia} and pending_id <> all(${liveHeaders.map(([id]) => id)}::text[])`,
    ),
    query<{ online: string; reporting: string }>(
      (db) => db`select count(*) filter (where received_at > now() - make_interval(secs => ${ONLINE_WITHIN_S})) as online,
                       count(*) as reporting
                  from public.relayer_reports`,
    ),
    query<SlashTotals>(
      (db) => db`select count(*) as slashes, coalesce(sum(amount::numeric), 0)::text as reward_wei,
                       coalesce(sum(burned::numeric), 0)::text as burned_wei
                  from public.bond_events
                 where kind = 'slashed' and block >= ${start.sepolia} and tx <> all(${liveSlashes.map((x) => x.tx)}::text[])`,
    ),
    query<Cursor>((db) => db`select chain, block, updated_at from public.indexer_cursors where stream = 'events'`),
  ]);
  const h = headers[0];
  const liveCount = (status: string) => liveHeaders.filter(([, x]) => x.status === status).length;
  const finalizedHeights = [
    ...(h.latest_finalized === null ? [] : [Number(h.latest_finalized)]),
    ...liveHeaders.flatMap(([, x]) => (x.status === 'finalized' && x.height !== null ? [x.height] : [])),
  ];
  const cursor = (chain: string) => cursors.find((c) => c.chain === chain);
  const sync = (chain: 'sepolia' | 'neutron', head: number) => {
    const c = cursor(chain);
    return c
      ? { indexedTo: Number(c.block), head, behind: Math.max(0, head - Number(c.block)), updatedAt: c.updated_at.toISOString() }
      : { indexedTo: null, head, behind: null, updatedAt: null };
  };
  return {
    sepoliaLive: live !== null,
    params,
    ethLightClient,
    headers: {
      source: historySource(live),
      pending: Number(h.pending) + liveCount('pending'),
      finalized: Number(h.finalized) + liveCount('finalized'),
      rejected: Number(h.rejected) + liveCount('rejected'),
      latestFinalizedHeight: finalizedHeights.length ? Math.max(...finalizedHeights) : null,
    },
    relayers: {
      source: 'index (signed reports)',
      onlineWithinSeconds: ONLINE_WITHIN_S,
      online: Number(relayers[0].online),
      reporting: Number(relayers[0].reporting),
    },
    slashing: {
      source: historySource(live),
      count: Number(slashes[0].slashes) + liveSlashes.length,
      // A slash splits one locked minimum bond: the reward is credited to the challenger.
      toChallengersWei: (BigInt(slashes[0].reward_wei) + sum(liveSlashes.map((x) => x.amount))).toString(),
      burnedWei: (BigInt(slashes[0].burned_wei) + sum(liveSlashes.map((x) => x.burned ?? 0n))).toString(),
    },
    index: {
      // Indexers read Sepolia only up to its finalized block, so lag is measured from there;
      // Neutron's blocks are final when committed.
      source: 'index cursors vs final chain heads',
      sepolia: sync('sepolia', heads.sepolia.finalized),
      neutron: sync('neutron', heads.neutron.height),
    },
  };
}

type EthStore = {
  finalized: { slot: string; beacon_root: string; execution_block_hash: string };
  next_sync_committee_root: string | null;
  period: string;
};

/** What Neutron's eth-light-client has finalized of Sepolia's beacon chain. */
export async function ethLightClientState(dep: Deployment) {
  const s = await smartQuery<EthStore>(dep.neutron.contracts.eth_light_client, { store: {} });
  return {
    source: 'neutron',
    finalizedSlot: Number(s.finalized.slot),
    period: Number(s.period),
    nextCommitteeKnown: s.next_sync_committee_root !== null,
  };
}

export async function chainHeads(dep: Deployment) {
  const [block, finalized, neutron] = await Promise.all([
    chainRead('sepolia head', () => sepolia(dep).getBlockNumber({ cacheTime: 0 })),
    chainRead('sepolia finalized block', () => sepolia(dep).getBlock({ blockTag: 'finalized' })),
    neutronStatus(),
  ]);
  return {
    sepolia: { block: Number(block), finalized: Number(finalized.number) },
    neutron: { height: neutron.height, time: neutron.time },
  };
}

type ReportRow = {
  evm_address: string;
  neutron_address: string | null;
  operator: string;
  roles: string[];
  version: string;
  sepolia_block: string | null;
  neutron_height: string | null;
  issued_at: Date;
  received_at: Date;
  first_seen_at: Date;
};

function reportView(r: ReportRow, now: number) {
  return {
    evmAddress: r.evm_address,
    neutronAddress: r.neutron_address,
    operator: r.operator,
    roles: r.roles,
    version: r.version,
    sync: {
      sepoliaBlock: r.sepolia_block === null ? null : Number(r.sepolia_block),
      neutronHeight: r.neutron_height === null ? null : Number(r.neutron_height),
    },
    lastReportAt: r.received_at.toISOString(),
    firstSeenAt: r.first_seen_at.toISOString(),
    online: now - r.received_at.getTime() <= ONLINE_WITHIN_S * 1000,
  };
}

async function bondOf(dep: Deployment, addr: Address) {
  const c = sepolia(dep);
  const bm = { address: dep.sepolia.contracts.bond_manager, abi: BondManagerAbi } as const;
  const [acct, available] = await chainRead('bond account', () =>
    Promise.all([
      c.readContract({ ...bm, functionName: 'accountOf', args: [addr] }),
      c.readContract({ ...bm, functionName: 'available', args: [addr] }),
    ]),
  );
  return {
    source: 'sepolia',
    balanceWei: acct.balance,
    lockedWei: acct.locked,
    withdrawingWei: acct.withdrawing,
    availableWei: available,
    withdrawableAt: acct.withdrawableAt === BigInt(0) ? null : new Date(Number(acct.withdrawableAt) * 1000).toISOString(),
  };
}

export async function bondedBalance(dep: Deployment, addr: Address): Promise<{ bonded: bigint; minBond: bigint }> {
  const c = sepolia(dep);
  const bm = { address: dep.sepolia.contracts.bond_manager, abi: BondManagerAbi } as const;
  const [acct, minBond] = await chainRead('bond check', () =>
    Promise.all([
      c.readContract({ ...bm, functionName: 'accountOf', args: [addr] }),
      c.readContract({ ...bm, functionName: 'minBond' }),
    ]),
  );
  return { bonded: acct.balance - acct.withdrawing, minBond };
}

export async function relayerList(limit: number) {
  const dep = await deployment();
  const rows = await query<ReportRow>(
    (db) => db`select * from public.relayer_reports order by received_at desc limit ${limit}`,
  );
  const now = Date.now();
  const bonds = await Promise.all(rows.map((r) => bondOf(dep, r.evm_address as Address)));
  return rows.map((r, i) => ({ ...reportView(r, now), bond: bonds[i] }));
}

type ActivityRow = { kind: string; chain: string; block: string; block_time: Date | null; tx: string; detail: unknown };
type ActivityItem = { kind: string; chain: string; block: number; blockTime: string | null; tx: string; detail: unknown; final: boolean };
/** Fields of an indexed header that the overlay only has the pending ID of. */
type IndexedHeader = { pending_id: string; height: string; submitted_tx: string };

const indexedHeaders = (live: Unfinalized | null) => {
  const ids = [...(live?.resolved.keys() ?? [])];
  return ids.length === 0
    ? Promise.resolve([])
    : query<IndexedHeader>(
        (db) => db`select pending_id, height, submitted_tx from public.tm_headers where pending_id = any(${ids}::text[])`,
      );
};

type MessageAmounts = { id: string; amount: string | null; fee: string | null };

/** What a relayer did on Sepolia above the index, as public.relayer_activity will list it. */
export function liveActivity(live: Unfinalized, evm: string, headers: IndexedHeader[], messages: MessageAmounts[]): ActivityItem[] {
  const items: ActivityItem[] = [];
  const add = (kind: string, at: { tx: string; block: number; at: Date }, detail: unknown) =>
    items.push({ kind, chain: 'sepolia', block: at.block, blockTime: at.at.toISOString(), tx: at.tx, detail, final: false });
  for (const h of live.headers.values()) {
    if (h.submitter === evm) add('header_submitted', h.submitted, { height: h.height, status: h.status });
  }
  const heights = new Map(headers.map((h) => [h.pending_id, Number(h.height)]));
  for (const [id, h] of [...live.headers, ...live.resolved]) {
    if (h.status === 'rejected' && h.challenger === evm) {
      add('challenge_won', h.resolved, { height: h.height ?? heights.get(id) ?? null, index: h.challengedIndex });
    }
  }
  for (const [id, x] of live.executed) {
    if (x.executor !== evm) continue;
    const m = messages.find((y) => y.id === id);
    add('message_executed', x, { id, amount: m?.amount ?? null, fee: m?.fee ?? null });
  }
  for (const b of live.bonds) {
    if (b.relayer !== evm) continue;
    add(`bond_${b.kind}`, b, { amount: b.amount.toString(), burned: b.burned?.toString() ?? null, challenger: b.challenger });
  }
  return items;
}

const activityKey = (a: { tx: string; kind: string }) => `${a.tx} ${a.kind}`;

/** The index's activity with the overlay's merged in, newest first. */
export function mergeActivity(rows: ActivityRow[], live: Unfinalized | null, headers: IndexedHeader[], liveItems: ActivityItem[], limit: number) {
  const statusOf = new Map(headers.map((h) => [h.submitted_tx, resolutionOf(live, h.pending_id)?.status]));
  const fresh = new Set(liveItems.map(activityKey));
  const indexed = rows
    .filter((a) => !fresh.has(activityKey(a)))
    .map((a): ActivityItem => {
      const status = a.kind === 'header_submitted' ? statusOf.get(a.tx) : undefined;
      return {
        kind: a.kind,
        chain: a.chain,
        block: Number(a.block),
        blockTime: a.block_time?.toISOString() ?? null,
        tx: a.tx,
        detail: status ? { ...(a.detail as object), status } : a.detail,
        final: true,
      };
    });
  return [...liveItems, ...indexed].sort((a, b) => (b.blockTime ?? '').localeCompare(a.blockTime ?? '')).slice(0, limit);
}

export async function relayerDetail(addr: Address, page: PageRequest) {
  const [dep, live, start] = await Promise.all([deployment(), unfinalized(), deploymentStart()]);
  const lower = addr.toLowerCase();
  const liveSlashes = slashesIn(live).filter((x) => x.relayer === lower || x.challenger === lower);
  const [rows, bond, slashing, headers, messages] = await Promise.all([
    query<ReportRow>((db) => db`select * from public.relayer_reports where evm_address = ${lower}`),
    bondOf(dep, addr),
    query<{ slashed: string; lost_wei: string; won: string; earned_wei: string }>(
      (db) => db`select count(*) filter (where relayer = ${lower}) as slashed,
                       coalesce(sum(amount::numeric + coalesce(burned::numeric, 0)) filter (where relayer = ${lower}), 0)::text as lost_wei,
                       count(*) filter (where challenger = ${lower}) as won,
                       coalesce(sum(amount::numeric) filter (where challenger = ${lower}), 0)::text as earned_wei
                  from public.bond_events
                 where kind = 'slashed' and block >= ${start.sepolia} and (relayer = ${lower} or challenger = ${lower})
                   and tx <> all(${liveSlashes.map((x) => x.tx)}::text[])`,
    ),
    indexedHeaders(live),
    live && live.executed.size > 0
      ? query<MessageAmounts>((db) => db`select id, amount, fee from public.messages where id = any(${[...live.executed.keys()]}::text[])`)
      : [],
  ]);
  const report = rows[0] ? reportView(rows[0], Date.now()) : null;
  const neutronHex = rows[0]?.neutron_address ?? null;
  const liveItems = live ? liveActivity(live, lower, headers, messages) : [];
  const window = pageWindow(page, liveItems.length);
  const activity = await query<ActivityRow>(
    (db) => db`select * from public.relayer_activity(${lower}, ${neutronHex}, ${INDEX_PAGE})
                where block >= case chain when 'sepolia' then ${start.sepolia}::bigint else ${start.neutron}::bigint end
                  and tx || ' ' || kind <> all(${liveItems.map(activityKey)}::text[])
                order by block_time desc nulls last, tx, kind limit ${window.take} offset ${window.skip}`,
  );
  const shown = window.cut(mergeActivity(activity, live, headers, liveItems, Infinity));
  const lost = liveSlashes.filter((x) => x.relayer === lower);
  const won = liveSlashes.filter((x) => x.challenger === lower);
  return {
    sepoliaLive: live !== null,
    address: addr,
    report,
    bond,
    slashing: {
      source: historySource(live),
      // Each slash takes one locked minimum bond: the reward to the challenger plus the burn.
      slashed: {
        count: Number(slashing[0].slashed) + lost.length,
        lostWei: (BigInt(slashing[0].lost_wei) + sum(lost.map((x) => x.amount + (x.burned ?? 0n)))).toString(),
      },
      asChallenger: {
        count: Number(slashing[0].won) + won.length,
        earnedWei: (BigInt(slashing[0].earned_wei) + sum(won.map((x) => x.amount))).toString(),
      },
    },
    activity: {
      source: historySource(live),
      ...shown,
      /** Set on the last page when the index had more than it lists. */
      newestOnly: !shown.hasMore && window.skip + activity.length + liveItems.length >= INDEX_PAGE ? INDEX_PAGE : null,
    },
  };
}

export type HeaderRow = {
  pending_id: string;
  height: string;
  trusted_height: string;
  submitter: string;
  deadline: Date;
  status: string;
  challenger: string | null;
  challenged_index: number | null;
  submitted_tx: string;
  submitted_block_time: Date;
  resolved_tx: string | null;
  resolved_block_time: Date | null;
};

export const HEADER_STATUSES = ['pending', 'finalized', 'rejected', 'discarded', 'misbehaviour'] as const;

type HeaderStatus = (typeof HEADER_STATUSES)[number];
type HeaderView = ReturnType<typeof indexedHeaderView>;

const indexedHeaderView = (h: HeaderRow) => ({
  pendingId: h.pending_id,
  height: Number(h.height),
  trustedHeight: Number(h.trusted_height),
  submitter: h.submitter,
  status: h.status,
  deadline: h.deadline.toISOString(),
  challenger: h.challenger,
  challengedIndex: h.challenged_index,
  submittedTx: h.submitted_tx,
  submittedAt: h.submitted_block_time.toISOString(),
  resolvedTx: h.resolved_tx,
  resolvedAt: h.resolved_block_time?.toISOString() ?? null,
  /** False while the status comes from a block Sepolia has not finalized. */
  final: true,
});

const liveHeaderView = (id: string, h: LiveHeader): HeaderView => ({
  pendingId: id,
  height: h.height,
  trustedHeight: h.trustedHeight,
  submitter: h.submitter,
  status: h.status,
  deadline: h.deadline.toISOString(),
  challenger: h.challenger,
  challengedIndex: h.challengedIndex,
  submittedTx: h.submitted.tx,
  submittedAt: h.submitted.at.toISOString(),
  resolvedTx: h.resolved?.tx ?? null,
  resolvedAt: h.resolved?.at.toISOString() ?? null,
  final: false,
});

/** Indexed headers brought up to Sepolia's newest block, plus those submitted since. */
export function overlayHeaders(rows: HeaderRow[], live: Unfinalized | null, status: HeaderStatus | null, limit: number): HeaderView[] {
  const indexed = rows.map((row) => {
    const h = indexedHeaderView(row);
    const r = h.status === 'pending' ? resolutionOf(live, h.pendingId) : null;
    return r
      ? {
          ...h,
          status: r.status,
          challenger: r.challenger,
          challengedIndex: r.challengedIndex,
          resolvedTx: r.resolved.tx,
          resolvedAt: r.resolved.at.toISOString(),
          final: false,
        }
      : h;
  });
  const seen = new Set(indexed.map((h) => h.pendingId));
  const fresh = [...(live?.headers ?? [])].filter(([id]) => !seen.has(id)).map(([id, h]) => liveHeaderView(id, h));
  return [...fresh, ...indexed]
    .filter((h) => status === null || h.status === status)
    .sort((a, b) => b.submittedAt.localeCompare(a.submittedAt))
    .slice(0, limit);
}

/** One header by its pending ID, up to Sepolia's newest block; null when nothing knows it yet. */
export async function headerByPendingId(id: string): Promise<HeaderView | null> {
  const live = await unfinalized();
  const rows = await query<HeaderRow>(
    (db) => db`select pending_id, height, trusted_height, submitter, deadline, status, challenger,
                      challenged_index, submitted_tx, submitted_block_time, resolved_tx, resolved_block_time
                 from public.tm_headers where pending_id = ${id}`,
  );
  return overlayHeaders(rows, live, null, Infinity).find((h) => h.pendingId === id) ?? null;
}

export async function headerList(status: HeaderStatus | null, page: PageRequest) {
  const [live, start] = await Promise.all([unfinalized(), deploymentStart()]);
  // Headers the overlay knows may have any status in the index, so they are read apart from
  // the filtered page; the filter then runs on what the overlay makes of them.
  const ids = [...new Set([...(live?.resolved.keys() ?? []), ...(live?.headers.keys() ?? [])])];
  const window = pageWindow(page, ids.length);
  const [known, rows] = await Promise.all([
    ids.length === 0
      ? []
      : query<HeaderRow>(
          (db) => db`select pending_id, height, trusted_height, submitter, deadline, status, challenger,
                            challenged_index, submitted_tx, submitted_block_time, resolved_tx, resolved_block_time
                       from public.tm_headers
                      where submitted_block >= ${start.sepolia} and pending_id = any(${ids}::text[])`,
        ),
    query<HeaderRow>(
      (db) => db`select pending_id, height, trusted_height, submitter, deadline, status, challenger,
                        challenged_index, submitted_tx, submitted_block_time, resolved_tx, resolved_block_time
                   from public.tm_headers
                  where submitted_block >= ${start.sepolia}
                    and (${status}::text is null or status = ${status})
                    and pending_id <> all(${ids}::text[])
                  order by submitted_block_time desc, pending_id limit ${window.take} offset ${window.skip}`,
    ),
  ]);
  const { items, hasMore } = window.cut(overlayHeaders([...known, ...rows], live, status, Infinity));
  return { headers: items, hasMore, sepoliaLive: live !== null };
}

export type SlashRow = {
  tx: string;
  block: string;
  block_time: Date;
  relayer: string;
  challenger: string | null;
  reward: string;
  burned: string | null;
  height: string | null;
};

/** Every slash, newest first, with the rejected header it settled where one is known. */
export async function slashList(page: PageRequest) {
  const [live, start] = await Promise.all([unfinalized(), deploymentStart()]);
  const fresh = slashesIn(live).map((b) => b.tx as string);
  const window = pageWindow(page, fresh.length);
  const [rows, headers] = await Promise.all([
    query<SlashRow>(
      (db) => db`select b.tx, b.block, b.block_time, b.relayer, b.challenger, b.amount as reward, b.burned, h.height
                   from public.bond_events b
                   left join public.tm_headers h on h.resolved_tx = b.tx and h.status = 'rejected'
                  where b.kind = 'slashed' and b.block >= ${start.sepolia} and b.tx <> all(${fresh}::text[])
                  order by b.block desc, b.log_index desc
                  limit ${window.take} offset ${window.skip}`,
    ),
    indexedHeaders(live),
  ]);
  const heights = new Map(headers.map((h) => [h.pending_id, Number(h.height)]));
  const { items, hasMore } = window.cut(overlaySlashes(rows, live, heights, Infinity));
  return { source: historySource(live), slashes: items, hasMore, sepoliaLive: live !== null };
}

export function overlaySlashes(rows: SlashRow[], live: Unfinalized | null, heights: Map<string, number>, limit: number) {
  const rejected = new Map(
    [...(live?.headers ?? []), ...(live?.resolved ?? [])].flatMap(([id, h]) =>
      h.status === 'rejected' ? [[h.resolved.tx as string, h.height ?? heights.get(id) ?? null] as const] : [],
    ),
  );
  const fresh = slashesIn(live).reverse().map((b: LiveBondEvent) => ({
    tx: b.tx as string,
    block: b.block,
    blockTime: b.at.toISOString(),
    relayer: b.relayer,
    challenger: b.challenger,
    rewardWei: b.amount.toString(),
    burnedWei: (b.burned ?? 0n).toString(),
    headerHeight: rejected.get(b.tx) ?? null,
    final: false,
  }));
  const seen = new Set(fresh.map((x) => x.tx));
  const indexed = rows
    .filter((r) => !seen.has(r.tx))
    .map((r) => ({
      tx: r.tx,
      block: Number(r.block),
      blockTime: r.block_time.toISOString(),
      relayer: r.relayer,
      challenger: r.challenger,
      rewardWei: r.reward,
      burnedWei: r.burned ?? '0',
      headerHeight: r.height === null ? null : Number(r.height),
      final: true,
    }));
  return [...fresh, ...indexed].slice(0, limit);
}
