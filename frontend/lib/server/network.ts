import 'server-only';
import type { Address } from 'viem';
import { BondManagerAbi } from '@/lib/abi/BondManager';
import { TendermintLightClientAbi } from '@/lib/abi/TendermintLightClient';
import { query } from './db';
import { deployment } from './deployment';
import type { Deployment } from './manifest';
import { neutronStatus, smartQuery } from './neutron';
import { chainRead, sepolia } from './sepolia';

// The relayer network's state: contract parameters and heads from the chains, history from
// the index. Every figure carries where it came from.

/** A relayer counts as online while its last accepted report is this recent. */
export const ONLINE_WITHIN_S = 120;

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

type HeaderCounts = { pending: string; finalized: string; rejected: string; latest_finalized: string | null };
type SlashTotals = { slashes: string; reward_wei: string; burned_wei: string };
type Cursor = { chain: string; block: string; updated_at: Date };

export async function networkOverview() {
  const dep = await deployment();
  const [params, heads, ethLightClient, headers, relayers, slashes, cursors] = await Promise.all([
    networkParams(dep),
    chainHeads(dep),
    ethLightClientState(dep),
    query<HeaderCounts>(
      (db) => db`select count(*) filter (where status = 'pending')   as pending,
                       count(*) filter (where status = 'finalized') as finalized,
                       count(*) filter (where status = 'rejected')  as rejected,
                       max(height) filter (where status = 'finalized') as latest_finalized
                  from public.tm_headers`,
    ),
    query<{ online: string; reporting: string }>(
      (db) => db`select count(*) filter (where received_at > now() - make_interval(secs => ${ONLINE_WITHIN_S})) as online,
                       count(*) as reporting
                  from public.relayer_reports`,
    ),
    query<SlashTotals>(
      (db) => db`select count(*) as slashes, coalesce(sum(amount::numeric), 0)::text as reward_wei,
                       coalesce(sum(burned::numeric), 0)::text as burned_wei
                  from public.bond_events where kind = 'slashed'`,
    ),
    query<Cursor>((db) => db`select chain, block, updated_at from public.indexer_cursors where stream = 'events'`),
  ]);
  const h = headers[0];
  const cursor = (chain: string) => cursors.find((c) => c.chain === chain);
  const sync = (chain: 'sepolia' | 'neutron', head: number) => {
    const c = cursor(chain);
    return c
      ? { indexedTo: Number(c.block), head, behind: Math.max(0, head - Number(c.block)), updatedAt: c.updated_at.toISOString() }
      : { indexedTo: null, head, behind: null, updatedAt: null };
  };
  return {
    params,
    ethLightClient,
    headers: {
      source: 'index',
      pending: Number(h.pending),
      finalized: Number(h.finalized),
      rejected: Number(h.rejected),
      latestFinalizedHeight: h.latest_finalized === null ? null : Number(h.latest_finalized),
    },
    relayers: {
      source: 'index (signed reports)',
      onlineWithinSeconds: ONLINE_WITHIN_S,
      online: Number(relayers[0].online),
      reporting: Number(relayers[0].reporting),
    },
    slashing: {
      source: 'index',
      count: Number(slashes[0].slashes),
      // A slash splits one locked minimum bond: the reward is credited to the challenger.
      toChallengersWei: slashes[0].reward_wei,
      burnedWei: slashes[0].burned_wei,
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

export async function relayerDetail(addr: Address, limit: number) {
  const dep = await deployment();
  const lower = addr.toLowerCase();
  const [rows, bond, slashing] = await Promise.all([
    query<ReportRow>((db) => db`select * from public.relayer_reports where evm_address = ${lower}`),
    bondOf(dep, addr),
    query<{ slashed: string; lost_wei: string; won: string; earned_wei: string }>(
      (db) => db`select count(*) filter (where relayer = ${lower}) as slashed,
                       coalesce(sum(amount::numeric + coalesce(burned::numeric, 0)) filter (where relayer = ${lower}), 0)::text as lost_wei,
                       count(*) filter (where challenger = ${lower}) as won,
                       coalesce(sum(amount::numeric) filter (where challenger = ${lower}), 0)::text as earned_wei
                  from public.bond_events where kind = 'slashed' and (relayer = ${lower} or challenger = ${lower})`,
    ),
  ]);
  const report = rows[0] ? reportView(rows[0], Date.now()) : null;
  const neutronHex = rows[0]?.neutron_address ?? null;
  const activity = await query<ActivityRow>(
    (db) => db`select * from public.relayer_activity(${lower}, ${neutronHex}, ${limit})`,
  );
  return {
    address: addr,
    report,
    bond,
    slashing: {
      source: 'index',
      // Each slash takes one locked minimum bond: the reward to the challenger plus the burn.
      slashed: { count: Number(slashing[0].slashed), lostWei: slashing[0].lost_wei },
      asChallenger: { count: Number(slashing[0].won), earnedWei: slashing[0].earned_wei },
    },
    activity: {
      source: 'index',
      items: activity.map((a) => ({
        kind: a.kind,
        chain: a.chain,
        block: Number(a.block),
        blockTime: a.block_time?.toISOString() ?? null,
        tx: a.tx,
        detail: a.detail,
      })),
    },
  };
}

type HeaderRow = {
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

export async function headerList(status: (typeof HEADER_STATUSES)[number] | null, limit: number) {
  const rows = await query<HeaderRow>(
    (db) => db`select pending_id, height, trusted_height, submitter, deadline, status, challenger,
                      challenged_index, submitted_tx, submitted_block_time, resolved_tx, resolved_block_time
                 from public.tm_headers
                where ${status}::text is null or status = ${status}
                order by submitted_block_time desc limit ${limit}`,
  );
  return rows.map((h) => ({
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
  }));
}

type SlashRow = {
  tx: string;
  block: string;
  block_time: Date;
  relayer: string;
  challenger: string | null;
  reward: string;
  burned: string | null;
  height: string | null;
};

/** Every slash, newest first, with the rejected header it settled where the index has it. */
export async function slashList(limit: number) {
  const rows = await query<SlashRow>(
    (db) => db`select b.tx, b.block, b.block_time, b.relayer, b.challenger, b.amount as reward, b.burned, h.height
                 from public.bond_events b
                 left join public.tm_headers h on h.resolved_tx = b.tx and h.status = 'rejected'
                where b.kind = 'slashed'
                order by b.block desc, b.log_index desc
                limit ${limit}`,
  );
  return rows.map((r) => ({
    tx: r.tx,
    block: Number(r.block),
    blockTime: r.block_time.toISOString(),
    relayer: r.relayer,
    challenger: r.challenger,
    rewardWei: r.reward,
    burnedWei: r.burned ?? '0',
    headerHeight: r.height === null ? null : Number(r.height),
  }));
}
