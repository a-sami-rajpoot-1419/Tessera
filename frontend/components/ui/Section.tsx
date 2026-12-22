/** A section rule: mono label, a hairline, and an optional note or link on the right. */
export function SectionRule({ label, children, id }: { label: string; children?: React.ReactNode; id?: string }) {
  return (
    <div className="flex items-center gap-4">
      <h2 id={id} className="m-0 font-mono text-[11px] font-normal tracking-[0.2em] text-stone-400">
        {label}
      </h2>
      <span aria-hidden="true" className="h-px flex-1 bg-stone-800" />
      {children && <div className="text-right font-mono text-xs text-stone-400">{children}</div>}
    </div>
  );
}

export function Panel({ children, className = '' }: { children: React.ReactNode; className?: string }) {
  return <div className={`rounded-[10px] border border-stone-800 bg-stone-900 ${className}`}>{children}</div>;
}

export function Eyebrow({ children }: { children: React.ReactNode }) {
  return <div className="font-mono text-[11px] tracking-[0.2em] text-stone-400">{children}</div>;
}
