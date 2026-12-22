'use client';

import { appHref, usePublicConfig } from '@/lib/client/config';

export function AppCard(p: {
  app: 'network' | 'tusdc';
  eyebrow: string;
  title: string;
  body: string;
  points: string[];
  cta: string;
}) {
  const cfg = usePublicConfig();
  const href = appHref(cfg, p.app);
  // The app's own address, shown so visitors learn it ("network.example.org").
  const where = href.startsWith('http') ? new URL(href).host : href;
  return (
    <a
      href={href}
      className="group flex flex-col gap-5 rounded-xl border border-stone-800 bg-stone-900 p-9 text-stone-100 transition-colors hover:border-orange-400 hover:text-stone-100"
    >
      <div className="font-mono text-[11px] tracking-[0.15em] text-stone-400">
        {p.eyebrow} · {where}
      </div>
      <div className="font-display text-[44px] leading-[1.05]">{p.title}</div>
      <p className="m-0 leading-relaxed text-stone-300">{p.body}</p>
      <ul className="m-0 grid list-none grid-cols-2 gap-2.5 p-0 text-sm text-stone-300">
        {p.points.map((x) => (
          <li key={x}>
            <span aria-hidden="true" className="text-orange-400">
              →{' '}
            </span>
            {x}
          </li>
        ))}
      </ul>
      <span className="mt-auto font-semibold text-orange-400 group-hover:text-orange-300">{p.cta} →</span>
    </a>
  );
}
