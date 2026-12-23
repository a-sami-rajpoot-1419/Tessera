'use client';

import { Hash } from '@/components/ui/Hash';
import { useNow } from '@/components/ui/use-now';
import { sepoliaTxUrl, usePublicConfig } from '@/lib/client/config';
import { count, countdown, dateTime, duration, short } from '@/lib/client/format';
import type { Header, RelayerSummary } from '@/lib/client/types';
import { operatorName } from './operators';

const STATUS: Record<string, { label: string; cls: string; glyph: string }> = {
  pending: { label: 'CHALLENGEABLE', cls: 'text-amber-400', glyph: '◷' },
  finalized: { label: 'FINALIZED', cls: 'text-emerald-400', glyph: '✓' },
  rejected: { label: 'REJECTED', cls: 'text-red-400', glyph: '✕' },
  discarded: { label: 'DISCARDED', cls: 'text-stone-400', glyph: '○' },
  misbehaviour: { label: 'MISBEHAVIOUR', cls: 'text-red-400', glyph: '!' },
};

export function HeaderStatus({ h, now }: { h: Header; now: number }) {
  const s = STATUS[h.status] ?? { label: h.status.toUpperCase(), cls: 'text-stone-400', glyph: '·' };
  if (h.status === 'pending') {
    const left = countdown(h.deadline, now);
    return (
      <span className="font-mono text-xs text-amber-400">
        ◷ {left ? `CHALLENGEABLE · ${left}` : 'WINDOW CLOSED · AWAITING FINALIZE'}
      </span>
    );
  }
  return (
    <span className={`font-mono text-xs ${s.cls}`}>
      {s.glyph} {s.label}
    </span>
  );
}

/** What happened to a header, in words, from its on-chain fields only. */
export function headerOutcome(h: Header, windowSeconds: number | null, who: (a: string | null) => string): string {
  switch (h.status) {
    case 'pending':
      return 'Open to challenge by any watcher until the window closes.';
    case 'finalized':
      return windowSeconds === null
        ? 'Unchallenged through its window, then finalized.'
        : `Unchallenged for ${duration(windowSeconds)}, then finalized.`;
    case 'rejected':
      return `Signature ${h.challengedIndex ?? '?'} proven invalid by ${who(h.challenger)} · submitter's bond slashed.`;
    case 'discarded':
      return 'Not applied: the client was frozen, or restarted by a recovery, before it was finalized. Bond unlocked.';
    case 'misbehaviour':
      return 'Conflicted with a header already finalized at this height: the client froze.';
    default:
      return '';
  }
}

export function HeadersTable({
  headers,
  windowSeconds,
  relayers,
}: {
  headers: Header[];
  windowSeconds: number | null;
  relayers: Map<string, RelayerSummary>;
}) {
  const cfg = usePublicConfig();
  const now = useNow();
  const who = (a: string | null) => operatorName(relayers, a) ?? (a ? short(a) : 'unknown');
  return (
    <div className="overflow-x-auto rounded-[10px] border border-stone-800 bg-stone-900">
      <table className="data-table min-w-[980px]">
        <thead>
          <tr>
            <th scope="col" className="w-[11%]">HEIGHT</th>
            <th scope="col" className="w-[17%]">SUBMITTER</th>
            <th scope="col" className="w-[20%]">STATUS</th>
            <th scope="col" className="w-[32%]">OUTCOME</th>
            <th scope="col" className="w-[20%]">TX</th>
          </tr>
        </thead>
        <tbody>
          {headers.map((h) => (
            <tr key={h.pendingId}>
              <td className="font-mono" data-source="index:tm_headers.height, sepolia:HeaderSubmitted above it">
                #{count(h.height)}
              </td>
              <td className="font-mono">{who(h.submitter)}</td>
              <td>
                <HeaderStatus h={h} now={now} />
                <div className="mt-1 text-xs text-stone-500">
                  {dateTime(h.submittedAt)}
                  {!h.final && ' · block not final yet'}
                </div>
              </td>
              <td className="text-stone-400">{headerOutcome(h, windowSeconds, who)}</td>
              <td className="text-sm">
                <div>
                  <span className="text-xs text-stone-500">submitted </span>
                  <Hash value={h.submittedTx} href={sepoliaTxUrl(cfg, h.submittedTx)} />
                </div>
                {h.resolvedTx && (
                  <div className="mt-1">
                    <span className="text-xs text-stone-500">{h.status === 'rejected' ? 'challenged ' : 'resolved '}</span>
                    <Hash value={h.resolvedTx} href={sepoliaTxUrl(cfg, h.resolvedTx)} />
                  </div>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
