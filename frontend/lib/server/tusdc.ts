import 'server-only';
import { getAddress, isAddress } from 'viem';
import { BridgeVaultAbi } from '@/lib/abi/BridgeVault';
import { TUSDCAbi } from '@/lib/abi/TUSDC';
import { query } from './db';
import { deployment } from './deployment';
import { ApiError } from './errors';
import { neutronBytes } from './manifest';
import { smartQuery } from './neutron';
import { chainRead, sepolia } from './sepolia';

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
  const dep = await deployment();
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
                             from public.messages where stage = 'executed') m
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

type MessageRow = {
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
};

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
    sent: { tx: m.sent_tx, block: Number(m.sent_block), at: m.sent_block_time.toISOString() },
    executed: m.executed_tx
      ? {
          tx: m.executed_tx,
          block: Number(m.executed_block),
          at: m.executed_block_time?.toISOString() ?? null,
          executor: m.executor,
        }
      : null,
    latencySeconds: m.latency_seconds === null ? null : Number(m.latency_seconds),
  };
}

const MESSAGE_ID = /^0x[0-9a-f]{64}$/;

export async function transferById(id: string) {
  const lower = id.toLowerCase();
  if (!MESSAGE_ID.test(lower)) throw new ApiError('BAD_REQUEST', 'A transfer ID is 32 bytes of hex.');
  const rows = await query<MessageRow>((db) => db`select * from public.messages where id = ${lower}`);
  if (!rows[0]) throw new ApiError('NOT_FOUND', 'No transfer with this ID has been indexed yet.');
  const m = rows[0];
  // What the transfer waits for next, so the UI can say it without guessing.
  let waitingFor: unknown = null;
  if (m.stage === 'sent' && m.src_chain === 'neutron') {
    const [h] = await query<{ height: string; deadline: Date }>(
      (db) => db`select height, deadline from public.tm_headers
                  where status = 'pending' and not superseded and height > ${m.sent_block}
                  order by deadline asc limit 1`,
    );
    waitingFor = h
      ? { kind: 'header-challenge-window', height: Number(h.height), until: h.deadline.toISOString() }
      : { kind: 'header-submission', afterHeight: Number(m.sent_block) };
  } else if (m.stage === 'sent' && m.src_chain === 'sepolia') {
    waitingFor = { kind: 'ethereum-finality', block: Number(m.sent_block) };
  } else if (m.stage === 'provable') {
    waitingFor = { kind: 'execution' };
  }
  return { ...transferView(m), waitingFor, proof: await proofOf(m) };
}

type HeaderRow = {
  height: string;
  submitter: string;
  status: 'pending' | 'finalized';
  deadline: Date;
  submitted_tx: string;
  submitted_block_time: Date;
  resolved_tx: string | null;
  resolved_block_time: Date | null;
};
type ExecHeaderRow = { block_number: string; proven_tx: string; proven_block_time: Date };

/**
 * What makes the transfer provable on the other chain: for Neutron → Sepolia, the Neutron
 * header above the burn's height relayed to Sepolia (a finalized one first, else the
 * earliest still in its challenge window; rejected or discarded ones never prove anything,
 * nor do headers a client recovery dropped, unless the transfer was executed by then);
 * for Sepolia → Neutron, the first Sepolia execution header at or above the lock's
 * block proven to Neutron's light client. Null while there is none.
 */
async function proofOf(m: MessageRow) {
  if (m.src_chain === 'neutron') {
    const [h] = await query<HeaderRow>(
      (db) => db`select height, submitter, status, deadline, submitted_tx, submitted_block_time, resolved_tx, resolved_block_time
                   from public.tm_headers
                  where height > ${m.sent_block} and status in ('pending', 'finalized')
                    and (not superseded or resolved_block <= ${m.executed_block})
                  order by status = 'finalized' desc, superseded asc, submitted_block_time asc, height asc limit 1`,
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
  const rows = await query<MessageRow>((db) => db`select * from public.account_transfers(${hex}, ${limit})`);
  return rows.map(transferView);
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
