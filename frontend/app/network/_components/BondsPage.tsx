'use client';

import Link from 'next/link';
import { useState } from 'react';
import { Hash } from '@/components/ui/Hash';
import { ListBox, PAGE_ROWS } from '@/components/ui/ListBox';
import { Freshness, LiveError } from '@/components/ui/LiveNote';
import { Eyebrow, SectionRule } from '@/components/ui/Section';
import { Stat, StatRow } from '@/components/ui/Stat';
import { appHref, sepoliaTxUrl, usePublicConfig } from '@/lib/client/config';
import { count, dateTime, duration, eth, short } from '@/lib/client/format';
import { useLive } from '@/lib/client/live';
import type { NetworkOverview, SlashesResponse } from '@/lib/client/types';
import { historyLabel, SepoliaUnread } from './history';
import { operatorName, useRelayers } from './operators';

export function BondsPage() {
  const cfg = usePublicConfig();
  const ov = useLive<NetworkOverview>('/api/v1/network/overview', 15_000);
  const [page, setPage] = useState(0);
  const sl = useLive<SlashesResponse>(`/api/v1/network/slashes?limit=${PAGE_ROWS}&offset=${page * PAGE_ROWS}`, 15_000);
  const { byAddress } = useRelayers(30_000);
  const b = ov.data?.params.bonds;
  const w = ov.data?.params.lightClient.challengeWindowSeconds;
  const who = (a: string | null) => operatorName(byAddress, a) ?? (a ? short(a) : 'unknown');
  return (
    <>
      <Eyebrow>BONDS &amp; SLASHING</Eyebrow>
      <h1 className="mt-2.5 font-display text-5xl text-stone-100">What a forged header costs.</h1>
      <p className="mt-4 max-w-3xl leading-relaxed text-stone-300">
        Relayers bond ETH in <span className="font-mono">BondManager</span>. Every header a relayer submits locks one
        minimum bond until its {w === undefined ? 'challenge window' : `${duration(w)} challenge window`} ends. If a
        watcher proves a signature in it invalid, that locked bond is slashed: half goes to the watcher, half is burned.
        Withdrawals wait out a delay, so a relayer cannot pull its bond from under a pending header.
      </p>

      <div className="mt-8 space-y-3">
        <LiveError live={ov} what="the bond parameters" />
      </div>
      <div className="mt-4">
        <StatRow busy={ov.loading}>
          <Stat
            label="TOTAL BONDED"
            loading={ov.loading}
            value={b ? eth(b.totalBondedWei) : null}
            note="all relayers, including withdrawing"
            source="sepolia:BondManager.totalBalance"
          />
          <Stat
            label="MINIMUM BOND"
            loading={ov.loading}
            value={b ? eth(b.minBondWei) : null}
            note="locked per pending header"
            source="sepolia:BondManager.minBond"
          />
          <Stat
            label="WITHDRAWAL DELAY"
            loading={ov.loading}
            value={b ? duration(b.withdrawalDelaySeconds) : null}
            note="from request to withdraw"
            source="sepolia:BondManager.withdrawalDelay"
          />
          <Stat
            label="BURNED BY SLASHES"
            loading={ov.loading}
            value={b ? eth(b.totalBurnedWei) : null}
            note={ov.data ? `${count(ov.data.slashing.count)} slash(es)` : undefined}
            source="sepolia:BondManager.totalBurned"
          />
        </StatRow>
      </div>

      <div className="mt-11">
        <SectionRule label="SLASH HISTORY · NEWEST FIRST">
          <Freshness live={sl} source={historyLabel(sl.data?.sepoliaLive)} />
        </SectionRule>
        <div className="mt-4 space-y-3">
          <LiveError live={sl} what="the slash history" />
          <SepoliaUnread sepoliaLive={sl.data?.sepoliaLive} />
          {sl.loading && <div aria-hidden="true" className="skeleton h-32 rounded-[10px]" />}
          {sl.data && sl.data.slashes.length === 0 && page === 0 && (
            <p className="rounded-[10px] border border-stone-800 bg-stone-900 p-6 text-stone-400">
              No relayer has been slashed on this network.
            </p>
          )}
          {sl.data && (sl.data.slashes.length > 0 || page > 0) && (
            <ListBox
              label="Slash history"
              page={page}
              rows={sl.data.slashes.length}
              hasMore={sl.data.hasMore}
              onPage={setPage}
              busy={sl.turning}
            >
              <table className="data-table min-w-[980px]">
                <thead>
                  <tr>
                    <th scope="col">TIME</th>
                    <th scope="col">HEADER</th>
                    <th scope="col">SLASHED RELAYER</th>
                    <th scope="col">CHALLENGER</th>
                    <th scope="col">TO CHALLENGER</th>
                    <th scope="col">BURNED</th>
                    <th scope="col">TX</th>
                  </tr>
                </thead>
                <tbody>
                  {sl.data.slashes.map((s) => (
                    <tr key={s.tx}>
                      <td className="font-mono text-xs whitespace-nowrap">
                        {dateTime(s.blockTime)}
                        {!s.final && <div className="text-stone-500">block not final yet</div>}
                      </td>
                      <td className="font-mono">{s.headerHeight === null ? '—' : `#${count(s.headerHeight)}`}</td>
                      <td>
                        <Link href={appHref(cfg, 'network', `/relayers/${s.relayer}`)} className="font-mono">
                          {who(s.relayer)}
                        </Link>
                      </td>
                      <td>
                        {s.challenger ? (
                          <Link href={appHref(cfg, 'network', `/relayers/${s.challenger}`)} className="font-mono">
                            {who(s.challenger)}
                          </Link>
                        ) : (
                          '—'
                        )}
                      </td>
                      <td className="font-mono" data-source="index:bond_events.amount">
                        {eth(s.rewardWei)}
                      </td>
                      <td className="font-mono" data-source="index:bond_events.burned">
                        {eth(s.burnedWei)}
                      </td>
                      <td className="text-sm">
                        <Hash value={s.tx} href={sepoliaTxUrl(cfg, s.tx)} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </ListBox>
          )}
        </div>
      </div>
    </>
  );
}
