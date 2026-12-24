import 'server-only';
import { getAddress, isAddress } from 'viem';
import { BridgeVaultAbi } from '@/lib/abi/BridgeVault';
import { TUSDCAbi } from '@/lib/abi/TUSDC';
import { query } from './db';
import { deployment, deploymentStart } from './deployment';
import { ApiError } from './errors';
import { neutronBytes } from './manifest';
import { smartQuery } from './neutron';
import { chainRead, sepolia } from './sepolia';
import { INDEX_PAGE } from './network';
import { resolutionOf, unfinalized, type LiveMessage, type Unfinalized } from './unfinalized';

// The tUSDC app: lock-and-mint backing, limits and transfers.

/**
 * fee <= amount / FEE_CAP_DIVISOR, from contracts-evm/src/libraries/TusdcPayload.sol. The
 * contract keeps it internal, so it cannot be read on-chain; tusdc.test.ts reads the Solidity
 * source and fails if the two differ.
 */
export const FEE_CAP_DIVISOR = 100;

/** Recent executed transfers the latency figures are computed over. */
export const LATENCY_SAMPLE = 100;

// BridgeMint creates its Token Factory denom at instantiation and never changes it, so one
// read per process is enough. A failed read is not kept.
let denom: Promise<string> | undefined;

/** The wrapped tUSDC denom on Neutron (factory/<bridge_mint>/tusdc). */
export function wrappedDenom(): Promise<string> {
  denom ??= deployment()
    .then((dep) => smartQuery<{ denom: string }>(dep.neutron.contracts.bridge_mint, { config: {} }))
    .then((c) => c.denom)
    .catch((err) => {
      denom = undefined;
      throw err;
    });
  return denom;
}

type Latency = { src_chain: string; n: string; p50: number | null; p90: number | null; max: number | null };

export async function tusdcOverview() {
  const [dep, start] = await Promise.all([deployment(), deploymentStart()]);
  const c = sepolia(dep);
  const vault = { address: dep.sepolia.contracts.bridge_vault, abi: BridgeVaultAbi } as const;
  const mint = dep.neutron.contracts.bridge_mint;
  const [[locked, decimals, symbol, paused, rateAvailable, rateCapacity], wrapped, mintAvailable, mintConfig, latency] =
    await Promise.all([
      chainRead('tusdc vault', () =>
        Promise.all([
          c.readContract({ address: dep.sepolia.contracts.tusdc, abi: TUSDCAbi, functionName: 'balanceOf', args: [vault.address] }),
          c.readContract({ address: dep.sepolia.contracts.tusdc, abi: TUSDCAbi, functionName: 'decimals' }),
          c.readContract({ address: dep.sepolia.contracts.tusdc, abi: TUSDCAbi, functionName: 'symbol' }),
          c.readContract({ ...vault, functionName: 'paused' }),
          c.readContract({ ...vault, functionName: 'rateLimitAvailable' }),
          c.readContract({ ...vault, functionName: 'rateLimitCapacity' }),
        ]),
      ),
      smartQuery<string>(mint, { supply: {} }),
      smartQuery<string>(mint, { rate_limit_available: {} }),
      smartQuery<{ denom: string; paused: boolean; rate_limit_capacity: string }>(mint, { config: {} }),
      query<Latency>(
        (db) => db`select src_chain, count(*) as n,
                          percentile_cont(0.5) within group (order by latency_seconds) as p50,
                          percentile_cont(0.9) within group (order by latency_seconds) as p90,
                          max(latency_seconds) as max
                     from (select src_chain, latency_seconds,
                                  row_number() over (partition by src_chain order by executed_block_time desc) as rn
                             from public.messages
                            where stage = 'executed'
                              and sent_block >= case src_chain when 'sepolia' then ${start.sepolia}::bigint else ${start.neutron}::bigint end) m
                    where rn <= ${LATENCY_SAMPLE}
                    group by src_chain`,
      ),
    ]);
  const lat = (src: string) => {
    const l = latency.find((x) => x.src_chain === src);
    return l
      ? { samples: Number(l.n), p50Seconds: Number(l.p50), p90Seconds: Number(l.p90), maxSeconds: Number(l.max) }
      : { samples: 0, p50Seconds: null, p90Seconds: null, maxSeconds: null };
  };
  return {
    token: { symbol, decimals, sepolia: dep.sepolia.contracts.tusdc, neutronDenom: mintConfig.denom },
    backing: {
      source: 'sepolia vault balance and neutron bridge-mint supply',
      lockedOnSepolia: locked,
      wrappedOnNeutron: wrapped,
      // Invariant I-1: the wrapped supply never exceeds what the vault holds.
      holds: BigInt(wrapped) <= locked,
    },
    limits: {
      source: 'contracts',
      feeCapDivisor: FEE_CAP_DIVISOR,
      sepolia: { paused, available: rateAvailable, capacity: rateCapacity },
      neutron: { paused: mintConfig.paused, available: mintAvailable, capacity: mintConfig.rate_limit_capacity },
    },
    latency: {
      source: `index, block times of the last ${LATENCY_SAMPLE} executed transfers per direction`,
      sepoliaToNeutron: lat('sepolia'),
      neutronToSepolia: lat('neutron'),
    },
  };
}

export type MessageRow = {
  id: string;
  src_chain: string;
  dst_chain: string;
  nonce: string;
  sender: string | null;
  recipient: string | null;
  amount: string | null;
  fee: string | null;
  sent_tx: string;
  sent_block: string;
  sent_block_time: Date;
  executed_tx: string | null;
  executed_block: string | null;
  executed_block_time: Date | null;
  executor: string | null;
  stage: 'sent' | 'provable' | 'executed';
  latency_seconds: string | null;
  /** Read from Sepolia blocks that are not finalized yet, so a reorg could still undo it. */
  sent_unfinalized?: boolean;
  executed_unfinalized?: boolean;
};

/** A transfer sent on Sepolia above the index, as the index will hold it. */
function liveRow(m: LiveMessage): MessageRow {
  return {
    id: m.id,
    src_chain: 'sepolia',
    dst_chain: 'neutron',
    nonce: m.nonce,
    sender: m.sender,
    recipient: m.recipient,
    amount: m.amount,
    fee: m.fee,
    sent_tx: m.tx,
    sent_block: String(m.block),
    sent_block_time: m.at,
    executed_tx: null,
    executed_block: null,
    executed_block_time: null,
    executor: null,
    stage: 'sent',
    latency_seconds: null,
    sent_unfinalized: true,
  };
}

/** Brings an indexed Neutron → Sepolia transfer up to Sepolia's newest block. */
export function withLive(m: MessageRow, live: Unfinalized | null): MessageRow {
  if (!live || m.src_chain !== 'neutron' || m.stage === 'executed') return m;
  const x = live.executed.get(m.id);
  if (x) {
    return {
      ...m,
      stage: 'executed',
      executed_tx: x.tx,
      executed_block: String(x.block),
      executed_block_time: x.at,
      executor: x.executor,
      latency_seconds: String((x.at.getTime() - m.sent_block_time.getTime()) / 1000),
      executed_unfinalized: true,
    };
  }
  // SPEC §6.7: provable against a finalized header above the burn, or the state the client
  // restarted from. A recovery drops what came before it, including what the index knows.
  const sent = Number(m.sent_block);
  const after = live.recovered?.block ?? -1;
  const provable =
    (m.stage === 'provable' && !live.recovered) ||
    (live.recovered !== null && live.recovered.height > sent) ||
    [...live.headers.values()].some((h) => h.status === 'finalized' && h.height > sent && h.submitted.block >= after) ||
    (!live.recovered && [...live.resolved.values()].some((h) => h.status === 'finalized' && h.height !== null && h.height > sent));
  return { ...m, stage: provable ? 'provable' : 'sent' };
}

function transferView(m: MessageRow) {
  return {
    id: m.id,
    direction: m.src_chain === 'sepolia' ? 'sepolia-to-neutron' : 'neutron-to-sepolia',
    stage: m.stage,
    nonce: m.nonce,
    sender: m.sender,
    recipient: m.recipient,
    amount: m.amount,
    fee: m.fee,
    sent: { tx: m.sent_tx, block: Number(m.sent_block), at: m.sent_block_time.toISOString(), final: !m.sent_unfinalized },
    executed: m.executed_tx
      ? {
          tx: m.executed_tx,
          block: Number(m.executed_block),
          at: m.executed_block_time?.toISOString() ?? null,
          executor: m.executor,
          final: !m.executed_unfinalized,
        }
      : null,
    latencySeconds: m.latency_seconds === null ? null : Number(m.latency_seconds),
  };
}

const MESSAGE_ID = /^0x[0-9a-f]{64}$/;

export async function transferById(id: string) {
  const lower = id.toLowerCase();
  if (!MESSAGE_ID.test(lower)) throw new ApiError('BAD_REQUEST', 'A transfer ID is 32 bytes of hex.');
  const live = await unfinalized();
  const [row] = await query<MessageRow>((db) => db`select * from public.messages where id = ${lower}`);
  const liveSent = live?.sent.get(lower);
  if (!row && !liveSent) throw new ApiError('NOT_FOUND', 'No transfer with this ID has been indexed yet.');
  const m = withLive(row ?? liveRow(liveSent!), live);
  const proof =
    m.src_chain === 'neutron'
      ? headerProof(mergeHeaders(await headersAbove(m.sent_block), live, Number(m.sent_block)), m)
      : await blockProof(m);
  // What the transfer waits for next, so the UI can say it without guessing.
  let waitingFor: unknown = null;
  if (m.stage === 'sent' && m.src_chain === 'neutron') {
    waitingFor =
      proof?.kind === 'neutron-header'
        ? { kind: 'header-challenge-window', height: proof.height, until: proof.deadline }
        : { kind: 'header-submission', afterHeight: Number(m.sent_block) };
  } else if (m.stage === 'sent' && m.src_chain === 'sepolia') {
    waitingFor = { kind: 'ethereum-finality', block: Number(m.sent_block) };
  } else if (m.stage === 'provable') {
    waitingFor = { kind: 'execution' };
  }
  return { ...transferView(m), waitingFor, proof, sepoliaLive: live !== null };
}

export type HeaderRow = {
  pending_id: string;
  height: string;
  submitter: string;
  status: 'pending' | 'finalized';
  superseded: boolean;
  deadline: Date;
  submitted_tx: string;
  submitted_block_time: Date;
  resolved_tx: string | null;
  resolved_block: string | null;
  resolved_block_time: Date | null;
};
type ExecHeaderRow = { block_number: string; proven_tx: string; proven_block_time: Date };

/** Candidates to prove a burn at this height: more than enough to outlast rejected ones. */
const HEADER_CANDIDATES = 20;

const headersAbove = (sentBlock: string) =>
  query<HeaderRow>(
    (db) => db`select pending_id, height, submitter, status, superseded, deadline, submitted_tx, submitted_block_time,
                      resolved_tx, resolved_block, resolved_block_time
                 from public.tm_headers
                where height > ${sentBlock} and status in ('pending', 'finalized')
                order by superseded asc, status = 'finalized' desc, submitted_block_time asc, height asc
                limit ${HEADER_CANDIDATES}`,
  );

/** The indexed headers brought up to Sepolia's newest block, plus those submitted since. */
export function mergeHeaders(indexed: HeaderRow[], live: Unfinalized | null, sentBlock: number): HeaderRow[] {
  if (!live) return indexed;
  const out: HeaderRow[] = [];
  const seen = new Set<string>();
  for (const h of indexed) {
    seen.add(h.pending_id);
    const row = { ...h, superseded: h.superseded || live.recovered !== null };
    const r = h.status === 'pending' ? resolutionOf(live, h.pending_id) : null;
    if (r && r.status !== 'finalized') continue;
    out.push(
      r
        ? { ...row, status: 'finalized', resolved_tx: r.resolved.tx, resolved_block: String(r.resolved.block), resolved_block_time: r.resolved.at }
        : row,
    );
  }
  for (const [id, h] of live.headers) {
    if (seen.has(id) || h.height <= sentBlock || (h.status !== 'pending' && h.status !== 'finalized')) continue;
    out.push({
      pending_id: id,
      height: String(h.height),
      submitter: h.submitter,
      status: h.status,
      superseded: live.recovered !== null && h.submitted.block < live.recovered.block,
      deadline: h.deadline,
      submitted_tx: h.submitted.tx,
      submitted_block_time: h.submitted.at,
      resolved_tx: h.resolved?.tx ?? null,
      resolved_block: h.resolved ? String(h.resolved.block) : null,
      resolved_block_time: h.resolved?.at ?? null,
    });
  }
  return out;
}

/**
 * The Neutron header that proves a burn on Sepolia: a finalized one first, else the earliest
 * still in its challenge window. Rejected or discarded ones never prove anything, nor do
 * headers a client recovery dropped, unless the transfer was executed by then.
 */
export function headerProof(headers: HeaderRow[], m: MessageRow) {
  const [h] = headers
    .filter((x) => !x.superseded || (x.resolved_block !== null && m.executed_block !== null && Number(x.resolved_block) <= Number(m.executed_block)))
    .sort(
      (a, b) =>
        Number(b.status === 'finalized') - Number(a.status === 'finalized') ||
        Number(a.superseded) - Number(b.superseded) ||
        a.submitted_block_time.getTime() - b.submitted_block_time.getTime() ||
        Number(a.height) - Number(b.height),
    );
  return h
    ? {
        kind: 'neutron-header' as const,
        height: Number(h.height),
        submitter: h.submitter,
        status: h.status,
        deadline: h.deadline.toISOString(),
        submitted: { tx: h.submitted_tx, at: h.submitted_block_time.toISOString() },
        finalized: h.resolved_tx && h.resolved_block_time ? { tx: h.resolved_tx, at: h.resolved_block_time.toISOString() } : null,
      }
    : null;
}

/** The first Sepolia execution header at or above the lock's block proven to Neutron's light client. */
async function blockProof(m: MessageRow) {
  const [x] = await query<ExecHeaderRow>(
    (db) => db`select block_number, proven_tx, proven_block_time from public.eth_execution_headers
                where block_number >= ${m.sent_block} order by proven_block_time asc limit 1`,
  );
  return x
    ? { kind: 'sepolia-block' as const, block: Number(x.block_number), proven: { tx: x.proven_tx, at: x.proven_block_time.toISOString() } }
    : null;
}

/** An EVM address, or an address with the CosmWasm chain's prefix, as the index's 0x-hex form. */
export function accountHex(raw: string, prefix: string): string {
  if (isAddress(raw, { strict: false })) return raw.toLowerCase();
  try {
    return `0x${Buffer.from(neutronBytes(raw, prefix)).toString('hex')}`;
  } catch {
    throw new ApiError('BAD_REQUEST', `account must be a 0x EVM address or a ${prefix}1 address.`);
  }
}

export async function transfersOf(account: string, limit: number) {
  const hex = accountHex(account, (await deployment()).neutron.chain.bech32_prefix);
  const [live, start] = await Promise.all([unfinalized(), deploymentStart()]);
  const rows = await query<MessageRow>(
    (db) => db`select * from public.account_transfers(${hex}, ${INDEX_PAGE})
                where sent_block >= case src_chain when 'sepolia' then ${start.sepolia}::bigint else ${start.neutron}::bigint end
                order by sent_block_time desc limit ${limit}`,
  );
  const known = new Set(rows.map((m) => m.id));
  const sent = [...(live?.sent.values() ?? [])].filter((m) => !known.has(m.id) && (m.sender === hex || m.recipient === hex)).map(liveRow);
  const transfers = [...sent, ...rows.map((m) => withLive(m, live))]
    .sort((a, b) => b.sent_block_time.getTime() - a.sent_block_time.getTime())
    .slice(0, limit)
    .map(transferView);
  return { transfers, sepoliaLive: live !== null };
}

/**
 * A Sepolia account's tUSDC as the bridge form needs it: balance, what BridgeVault may pull,
 * and when the faucet next pays it, read at the latest block.
 */
export async function sepoliaAccount(address: string) {
  if (!isAddress(address, { strict: false })) throw new ApiError('BAD_REQUEST', 'Give a 0x Sepolia address.');
  const owner = getAddress(address);
  const dep = await deployment();
  const c = sepolia(dep);
  const token = { address: dep.sepolia.contracts.tusdc, abi: TUSDCAbi } as const;
  const [balance, allowance, lastClaim, claimAmount, cooldown] = await chainRead('tusdc account', () =>
    Promise.all([
      c.readContract({ ...token, functionName: 'balanceOf', args: [owner] }),
      c.readContract({ ...token, functionName: 'allowance', args: [owner, dep.sepolia.contracts.bridge_vault] }),
      c.readContract({ ...token, functionName: 'lastClaim', args: [owner] }),
      c.readContract({ ...token, functionName: 'CLAIM_AMOUNT' }),
      c.readContract({ ...token, functionName: 'CLAIM_COOLDOWN' }),
    ]),
  );
  return {
    source: 'sepolia',
    address: owner,
    balance,
    allowance,
    faucet: {
      amount: claimAmount,
      cooldownSeconds: Number(cooldown),
      // TUSDC.claim: the first claim is always allowed, then once per cooldown.
      nextClaimAt: lastClaim === 0n ? null : new Date(Number(lastClaim + cooldown) * 1000).toISOString(),
    },
  };
}
