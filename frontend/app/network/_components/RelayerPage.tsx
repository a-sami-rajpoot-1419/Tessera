'use client';

import Link from 'next/link';
import { useState } from 'react';
import { Hash } from '@/components/ui/Hash';
import { ListBox, PAGE_ROWS } from '@/components/ui/ListBox';
import { Freshness, LiveError } from '@/components/ui/LiveNote';
import { Panel, SectionRule } from '@/components/ui/Section';
import { useNow } from '@/components/ui/use-now';
import { appHref, neutronTxUrl, sepoliaTxUrl, usePublicConfig } from '@/lib/client/config';
import { ago, count, dateTime, duration, eth, short, units } from '@/lib/client/format';
import { useLive } from '@/lib/client/live';
import type { NetworkOverview, RelayerDetail, TusdcOverview } from '@/lib/client/types';
import { useWallet } from '@/lib/client/wallet';
import { BondActions } from './BondActions';
import { historyLabel, SepoliaUnread } from './history';
import { behind, StatusPill } from './RelayersTable';

type Activity = RelayerDetail['activity']['items'][number];
type Detail = Record<string, string | number | boolean | null | undefined>;

const ROLE_OF: Record<string, string> = {
  header_submitted: 'header-relay',
  challenge_won: 'watcher',
  message_executed: 'executor',
  eth_update: 'eth-updater',
};

/** One activity row in words, from the event and its detail fields only. */
export function describeActivity(a: Activity, token: { decimals: number; symbol: string } | null, cosmos: string): string {
  const d = (a.detail ?? {}) as Detail;
  const num = (k: string) => (typeof d[k] === 'number' ? count(d[k] as number) : '?');
  const wei = (k: string) => (typeof d[k] === 'string' ? eth(d[k] as string) : '?');
  switch (a.kind) {
    case 'header_submitted':
      return `Submitted ${cosmos} header #${num('height')} · now ${String(d.status ?? 'unknown')}`;
    case 'challenge_won':
      return `Proved signature ${num('index')} of header #${num('height')} invalid · header rejected`;
    case 'message_executed': {
      const amount = typeof d.amount === 'string' ? BigInt(d.amount) : null;
      const fee = typeof d.fee === 'string' ? BigInt(d.fee) : null;
      const where = a.chain === 'sepolia' ? 'Sepolia' : cosmos;
      if (amount === null || fee === null || !token) return `Executed a message on ${where}`;
      return `Executed a message on ${where} · ${units(amount - fee, token.decimals)} ${token.symbol} to the recipient, fee ${units(fee, token.decimals)} ${token.symbol}`;
    }
    case 'eth_update':
      return `Applied a Sepolia finality update · slot ${num('finalized_slot')}${d.rotated ? ' · sync committee rotated' : ''}`;
    case 'bond_deposited':
      return `Deposited ${wei('amount')} into its bond`;
    case 'bond_withdrawal_requested':
      return `Requested a withdrawal of ${wei('amount')}`;
    case 'bond_withdrawal_cancelled':
      return `Cancelled a withdrawal of ${wei('amount')}`;
    case 'bond_withdrawn':
      return `Withdrew ${wei('amount')}`;
    case 'bond_locked':
      return `${wei('amount')} locked behind a pending header`;
    case 'bond_unlocked':
      return `${wei('amount')} unlocked as a header settled`;
    case 'bond_slashed':
      return `Slashed: ${wei('amount')} to ${typeof d.challenger === 'string' ? short(d.challenger) : 'the challenger'}, ${wei('burned')} burned`;
    default:
      return a.kind;
  }
}

/** A reported height against the chain's final head. A bar would only show the height's
 * share of the chain since genesis, so the lag is given as a number. */
function SyncLine({ label, reported, head }: { label: string; reported: number | null; head: number | null | undefined }) {
  const lag = behind(head, reported);
  return (
    <div className="flex flex-wrap justify-between gap-x-3 gap-y-1 border-b border-stone-800 pb-3 text-sm last:border-0">
      <span className="text-stone-300">{label}</span>
      <span className="font-mono text-stone-400" data-source="relayer signed report vs final chain head">
        {reported === null ? 'not reported' : `${count(reported)} of ${head ? count(head) : '?'}`}
        {lag !== null && <span className={lag === 0 ? 'text-emerald-400' : undefined}> · {lag === 0 ? 'at head' : `${count(lag)} behind`}</span>}
      </span>
    </div>
  );
}

export function RelayerPage({ address }: { address: `0x${string}` }) {
  const cfg = usePublicConfig();
  const now = useNow();
  const { account } = useWallet();
  const [page, setPage] = useState(0);
  const live = useLive<RelayerDetail>(`/api/v1/network/relayers/${address}?limit=${PAGE_ROWS}&offset=${page * PAGE_ROWS}`, 10_000);
  const ov = useLive<NetworkOverview>('/api/v1/network/overview', 15_000);
  const tusdc = useLive<TusdcOverview>('/api/v1/tusdc/overview', 0);
  const d = live.data;
  const r = d?.report;
  const minBond = ov.data ? BigInt(ov.data.params.bonds.minBondWei) : null;
  const mine = account !== null && account.toLowerCase() === address.toLowerCase();
  const token = tusdc.data ? { decimals: tusdc.data.token.decimals, symbol: tusdc.data.token.symbol } : null;

  return (
    <>
      <Link href={appHref(cfg, 'network', '/relayers')} className="text-sm">
        ← All relayers
      </Link>
      <div className="mt-5 flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <h1 className="font-display text-5xl text-stone-100">{r?.operator ?? short(address)}</h1>
          <div className="mt-2 flex flex-wrap gap-x-3 font-mono text-xs text-stone-400">
            <span>
              sepolia <Hash value={address} href={cfg.sepolia.explorer ? `${cfg.sepolia.explorer}/address/${address}` : null} />
            </span>
            {r?.neutronAddress && (
              <span>
                neutron <Hash value={r.neutronAddress} />
              </span>
            )}
            {r && <span>{r.version}</span>}
            {r && <span>reporting since {ago(r.firstSeenAt, now)}</span>}
          </div>
        </div>
        {r && (
          <div className="text-right">
            <StatusPill online={r.online} />
            <div className="mt-2 text-xs text-stone-400">last report {ago(r.lastReportAt, now)}</div>
          </div>
        )}
      </div>

      <div className="mt-6 space-y-3">
        <LiveError live={live} what="this relayer" />
        <SepoliaUnread sepoliaLive={d?.sepoliaLive} />
        {d && !r && (
          <div role="status" className="rounded-[10px] border border-stone-700 bg-stone-900 p-4 text-stone-300">
            This address has not sent a signed report, so its roles and sync are unknown. Its bond and on-chain activity
            are shown below.
          </div>
        )}
      </div>

      {live.loading && <div aria-hidden="true" className="skeleton mt-6 h-64 rounded-xl" />}

      {d && (
        <>
          <div className="mt-6 grid gap-6 lg:grid-cols-2">
            <Panel className="p-7">
              <h2 className="font-mono text-[11px] font-normal tracking-[0.2em] text-stone-400">SYNC</h2>
              {r ? (
                <>
                  <div className="mt-5 space-y-3">
                    <SyncLine label="Sepolia · indexed block (to finalized)" reported={r.sync.sepoliaBlock} head={ov.data?.index.sepolia.head} />
                    <SyncLine label={`${cfg.neutron.name} · indexed height`} reported={r.sync.neutronHeight} head={ov.data?.index.neutron.head} />
                  </div>
                  {r.sync.sepoliaBlock === null && (
                    <p className="mt-3 text-sm text-stone-400">Only the indexer role reports sync heights.</p>
                  )}
                  <div className="mt-5 flex flex-wrap gap-2">
                    {r.roles.map((role) => (
                      <span key={role} className="rounded-md border border-stone-700 px-2.5 py-1 font-mono text-xs text-stone-300">
                        {role}
                      </span>
                    ))}
                  </div>
                </>
              ) : (
                <p className="mt-4 text-stone-400">No report yet.</p>
              )}
            </Panel>

            <Panel className="p-7">
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <h2 className="font-mono text-[11px] font-normal tracking-[0.2em] text-stone-400">BOND · BondManager</h2>
                <span className={`text-xs ${mine ? 'text-emerald-400' : 'text-stone-400'}`}>
                  {mine ? 'your wallet · actions enabled' : 'connect this relayer’s wallet to manage it'}
                </span>
              </div>
              <dl className="mt-5 grid grid-cols-2 gap-x-6 gap-y-4">
                <div>
                  <dt className="font-mono text-[11px] tracking-[0.15em] text-stone-400">BALANCE</dt>
                  <dd className="mt-1 font-display text-3xl" data-source="sepolia:BondManager.accountOf">
                    {eth(d.bond.balanceWei)}
                  </dd>
                </div>
                <div>
                  <dt className="font-mono text-[11px] tracking-[0.15em] text-stone-400">AVAILABLE</dt>
                  <dd className="mt-1 font-display text-3xl" data-source="sepolia:BondManager.available">
                    {eth(d.bond.availableWei)}
                  </dd>
                </div>
                <div>
                  <dt className="font-mono text-[11px] tracking-[0.15em] text-stone-400">LOCKED</dt>
                  <dd className="mt-1 font-mono text-sm" data-source="sepolia:BondManager.accountOf">
                    {eth(d.bond.lockedWei)}
                    {minBond && minBond > BigInt(0) && ` · ${count(Number(BigInt(d.bond.lockedWei) / minBond))} header(s)`}
                  </dd>
                </div>
                <div>
                  <dt className="font-mono text-[11px] tracking-[0.15em] text-stone-400">WITHDRAWING</dt>
                  <dd className="mt-1 font-mono text-sm" data-source="sepolia:BondManager.accountOf">
                    {eth(d.bond.withdrawingWei)}
                    {d.bond.withdrawableAt &&
                      BigInt(d.bond.withdrawingWei) > BigInt(0) &&
                      (Date.parse(d.bond.withdrawableAt) > now
                        ? ` · ready in ${duration((Date.parse(d.bond.withdrawableAt) - now) / 1000)}`
                        : ' · ready')}
                  </dd>
                </div>
              </dl>
              {minBond !== null && BigInt(d.bond.balanceWei) - BigInt(d.bond.withdrawingWei) < minBond && (
                <p className="mt-4 text-sm text-amber-400">
                  Below the minimum bond of {eth(minBond)}: its reports are refused and it cannot submit headers.
                </p>
              )}
              {mine && <BondActions bond={d.bond} now={now} onDone={live.retry} />}
            </Panel>
          </div>

          <div className="mt-6 grid gap-6 lg:grid-cols-[1.6fr_1fr]">
            <section aria-labelledby="activity" className="min-w-0">
              <SectionRule label="ACTIVITY" id="activity">
                <Freshness live={live} source={historyLabel(d.sepoliaLive)} />
              </SectionRule>
              {d.activity.items.length === 0 && page === 0 ? (
                <p className="mt-4 rounded-[10px] border border-stone-800 bg-stone-900 p-6 text-stone-400">
                  No activity from this address yet.
                </p>
              ) : (
                <div className="mt-4">
                  <ListBox
                    label="Activity"
                    height="short"
                    page={page}
                    rows={d.activity.items.length}
                    hasMore={d.activity.hasMore}
                    onPage={setPage}
                    busy={live.turning}
                    note={d.activity.newestOnly !== null && `only the newest ${count(d.activity.newestOnly)} are listed`}
                  >
                    <table className="data-table min-w-[640px]">
                      <thead>
                        <tr>
                          <th scope="col">TIME</th>
                          <th scope="col">ROLE</th>
                          <th scope="col">ACTION</th>
                          <th scope="col">TX</th>
                        </tr>
                      </thead>
                      <tbody>
                        {d.activity.items.map((a) => (
                          <tr key={`${a.tx}-${a.kind}`}>
                            <td className="font-mono text-xs whitespace-nowrap">
                              {a.blockTime ? dateTime(a.blockTime) : `block ${count(a.block)}`}
                              {!a.final && <div className="text-stone-500">block not final yet</div>}
                            </td>
                            <td className="font-mono text-xs">{ROLE_OF[a.kind] ?? 'bond'}</td>
                            <td>{describeActivity(a, token, cfg.neutron.name)}</td>
                            <td className="text-sm">
                              <Hash value={a.tx} href={a.chain === 'neutron' ? neutronTxUrl(cfg, a.tx) : sepoliaTxUrl(cfg, a.tx)} />
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </ListBox>
                </div>
              )}
            </section>

            <section aria-labelledby="slashing" className="flex min-w-0 flex-col">
              <SectionRule label="SLASHING" id="slashing" />
              <Panel className="mt-4 flex-1 space-y-4 p-6">
                <div className="font-display text-2xl" data-source="index:bond_events(slashed)">
                  {d.slashing.slashed.count === 0
                    ? 'Never slashed.'
                    : `Slashed ${count(d.slashing.slashed.count)}× · ${eth(d.slashing.slashed.lostWei)} lost`}
                </div>
                <div>
                  <div className="font-mono text-[11px] tracking-[0.15em] text-stone-400">AS CHALLENGER</div>
                  <div className="mt-1 text-stone-300" data-source="index:bond_events(slashed).challenger">
                    {count(d.slashing.asChallenger.count)} challenge(s) won · {eth(d.slashing.asChallenger.earnedWei)} earned
                  </div>
                </div>
                <p className="text-sm leading-relaxed text-stone-400">
                  A slash takes one locked minimum bond: half to the challenger, half burned. Counted from BondManager{' '}
                  <span className="font-mono">Slashed</span> events.
                </p>
              </Panel>
            </section>
          </div>
        </>
      )}
    </>
  );
}
