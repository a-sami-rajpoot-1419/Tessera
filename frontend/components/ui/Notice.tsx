import { cn } from '@/lib/utils';

// The shared failure and status banners (design: States). role=alert for what blocks the
// visitor, role=status for what only informs.
const TONES = {
  wait: { border: 'border-amber-900', icon: 'text-amber-400', glyph: '◷' },
  warn: { border: 'border-amber-900', icon: 'text-amber-400', glyph: '!' },
  error: { border: 'border-red-900', icon: 'text-red-400', glyph: '✕' },
  info: { border: 'border-stone-700', icon: 'text-stone-400', glyph: '○' },
  ok: { border: 'border-emerald-900', icon: 'text-emerald-400', glyph: '✓' },
} as const;

export type Tone = keyof typeof TONES;

export function Notice({
  tone,
  title,
  children,
  action,
  className,
}: {
  tone: Tone;
  title: string;
  children?: React.ReactNode;
  action?: React.ReactNode;
  className?: string;
}) {
  const t = TONES[tone];
  return (
    <div
      role={tone === 'error' || tone === 'warn' ? 'alert' : 'status'}
      className={cn('flex gap-3 rounded-[10px] border bg-stone-900 p-4', t.border, className)}
    >
      <span aria-hidden="true" className={cn('font-mono leading-6', t.icon)}>
        {t.glyph}
      </span>
      <div className="min-w-0 flex-1">
        <div className="font-medium text-stone-100">{title}</div>
        {children && <div className="mt-1 text-sm leading-relaxed text-stone-400">{children}</div>}
        {action && <div className="mt-2.5">{action}</div>}
      </div>
    </div>
  );
}
