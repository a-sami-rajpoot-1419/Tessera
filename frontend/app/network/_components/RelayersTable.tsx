'use client';

import Link from 'next/link';
import { useNow } from '@/components/ui/use-now';
import { appHref, usePublicConfig } from '@/lib/client/config';
import { ago, count, eth, short } from '@/lib/client/format';
import type { RelayerSummary } from '@/lib/client/types';

/** Blocks between the chain head now and what the relayer last reported, never negative. */
export function behind(head: number | null | undefined, reported: number | null): number | null {
  if (head == null || reported === null) return null;
  return Math.max(0, head - reported);
}

function SyncCell({ reported, head, now, at }: { reported: number | null; head: number | null | undefined; now: number; at: string }) {
  const lag = behind(head, reported);
  if (reported === null) {
    return (
      <>
        <span className="font-mono">—</span>
        <div className="text-xs text-stone-400">no indexer role</div>
      </>
    );
  }
  return (
    <>
      <span className="font-mono" data-source="relayer signed report vs chain head">
        {lag === null ? `#${count(reported)}` : `head − ${count(lag)}`}
      </span>
      <div className="text-xs text-stone-400">reported {ago(at, now)}</div>
    </>
  );
}

export function StatusPill({ online }: { online: boolean }) {
  return online ? (
    <span className="rounded-full border border-emerald-800 px-2 py-1 font-mono text-xs text-emerald-400">● ONLINE</span>
  ) : (
    <span className="rounded-full border border-stone-700 px-2 py-1 font-mono text-xs text-stone-400">○ OFFLINE</span>
  );
}

export function RelayersTable({
  relayers,
  heads,
}: {
  relayers: RelayerSummary[];
  heads: { sepolia: number | null; neutron: number | null };
}) {
  const cfg = usePublicConfig();
  const now = useNow();
  return (
    <div className="overflow-x-auto rounded-[10px] border border-stone-800 bg-stone-900">
      <table className="data-table min-w-[980px]">
        <thead>
          <tr>
            <th scope="col" className="w-[18%]">OPERATOR</th>
            <th scope="col" className="w-[24%]">ROLES</th>
            <th scope="col" className="w-[15%]">SEPOLIA SYNC</th>
            <th scope="col" className="w-[15%]">{cfg.neutron.name.toUpperCase()} SYNC</th>
            <th scope="col" className="w-[14%]">BOND FREE</th>
            <th scope="col" className="w-[14%]">STATUS</th>
          </tr>
        </thead>
        <tbody>
          {relayers.map((r) => (
            <tr key={r.evmAddress}>
              <th scope="row" className="font-medium">
                <Link href={appHref(cfg, 'network', `/relayers/${r.evmAddress}`)} className="text-stone-100">
                  {r.operator}
                </Link>
                <div className="mt-1 font-mono text-xs text-stone-400" title={r.evmAddress}>
                  {short(r.evmAddress)}
                </div>
              </th>
              <td className="font-mono text-xs text-stone-300">{r.roles.join(' · ')}</td>
              <td>
                <SyncCell reported={r.sync.sepoliaBlock} head={heads.sepolia} now={now} at={r.lastReportAt} />
              </td>
              <td>
                <SyncCell reported={r.sync.neutronHeight} head={heads.neutron} now={now} at={r.lastReportAt} />
              </td>
              <td className="font-mono" data-source="sepolia:BondManager.available">
                {eth(r.bond.availableWei)}
              </td>
              <td>
                <StatusPill online={r.online} />
                {!r.online && <div className="mt-1.5 text-xs text-stone-400">last seen {ago(r.lastReportAt, now)}</div>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
