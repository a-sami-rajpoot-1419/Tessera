import { cn } from '@/lib/utils';

const NOTE_TONES = { muted: 'text-stone-400', ok: 'text-emerald-400', wait: 'text-amber-400', bad: 'text-red-400' } as const;

/**
 * One figure with its label and a note. `source` names where the figure was read
 * (data-source); `value` null shows a dash and `note` says why, never a stand-in number.
 */
export function Stat({
  label,
  value,
  suffix,
  note,
  tone = 'muted',
  source,
  loading,
}: {
  label: string;
  value: React.ReactNode | null;
  suffix?: React.ReactNode;
  note?: React.ReactNode;
  tone?: keyof typeof NOTE_TONES;
  source: string;
  loading?: boolean;
}) {
  return (
    <div className="bg-stone-900 p-5 sm:p-6">
      <div className="font-mono text-[11px] tracking-[0.15em] text-stone-400">{label}</div>
      {loading ? (
        <div aria-hidden="true" className="skeleton mt-3 h-9 w-24 rounded" />
      ) : (
        <div className="mt-2 font-display text-4xl leading-tight text-stone-100" data-source={source}>
          {value ?? '—'}
          {value !== null && suffix && <span className="ml-1.5 text-xl text-stone-400">{suffix}</span>}
        </div>
      )}
      {note && !loading && <div className={cn('mt-1 text-[13px]', NOTE_TONES[tone])}>{note}</div>}
    </div>
  );
}

export function StatRow({ children, busy }: { children: React.ReactNode; busy?: boolean }) {
  return (
    <div
      aria-busy={busy || undefined}
      className="grid gap-px overflow-hidden rounded-[10px] border border-stone-800 bg-stone-800 sm:grid-cols-2 lg:grid-cols-4"
    >
      {children}
    </div>
  );
}
