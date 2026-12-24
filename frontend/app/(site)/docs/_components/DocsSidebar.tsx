'use client';

import {
  Activity, BookOpen, Braces, ChevronDown, Coins, Compass, Database, FileCode2, FileText, FlaskConical, Network,
  Play, Radio, Scale, ScrollText, ShieldCheck, Terminal, TriangleAlert, Wallet, Zap, type LucideIcon,
} from 'lucide-react';
import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { useState } from 'react';
import { docHref } from '@/lib/client/doc-links';
import type { DocNavGroup } from '@/lib/docs';
import { cn } from '@/lib/utils';

const ICONS: Record<string, LucideIcon> = {
  overview: Compass,
  whitepaper: ScrollText,
  'getting-started': Play,
  'bridge-tusdc': Wallet,
  'run-a-relayer': Radio,
  operations: Activity,
  development: Terminal,
  architecture: Network,
  'light-clients': Zap,
  economics: Coins,
  'threat-model': ShieldCheck,
  limitations: TriangleAlert,
  specification: FileCode2,
  'http-api': Braces,
  database: Database,
  glossary: BookOpen,
  'research-note': FlaskConical,
  licensing: Scale,
};

export function DocsSidebar({ groups }: { groups: DocNavGroup[] }) {
  const pathname = usePathname();
  const [open, setOpen] = useState(false);
  const active = groups.flatMap((g) => g.pages).find((p) => docHref(p.slug) === pathname);

  return (
    <aside className="lg:sticky lg:top-6 lg:h-[calc(100vh-3rem)] lg:overflow-y-auto">
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        aria-controls="docs-nav"
        className="flex min-h-11 w-full items-center justify-between rounded-sm border border-stone-800 bg-stone-900 px-4 py-3 lg:hidden"
      >
        <span className="text-sm text-stone-200">{active?.title ?? 'Documentation'}</span>
        <ChevronDown size={14} aria-hidden="true" className={cn('text-stone-400 transition-transform', open && 'rotate-180')} />
      </button>

      <nav id="docs-nav" aria-label="Documentation" className={cn('mt-4 space-y-6 lg:mt-0', open ? 'block' : 'hidden lg:block')}>
        {groups.map((g) => (
          <div key={g.title}>
            <div className="mb-2 px-2 font-mono text-[10px] uppercase tracking-[0.2em] text-stone-400">{g.title}</div>
            <ul className="m-0 list-none space-y-0.5 p-0">
              {g.pages.map((p) => {
                const Icon = ICONS[p.slug] ?? FileText;
                const isActive = p.slug === active?.slug;
                return (
                  <li key={p.slug}>
                    <Link
                      href={docHref(p.slug)}
                      onClick={() => setOpen(false)}
                      aria-current={isActive ? 'page' : undefined}
                      className={cn(
                        'group flex min-h-11 items-center gap-3 rounded-sm px-2.5 py-2 text-sm transition lg:min-h-0',
                        isActive
                          ? 'bg-orange-400/10 text-orange-300'
                          : 'text-stone-400 hover:bg-stone-900/60 hover:text-stone-200',
                      )}
                    >
                      <Icon
                        size={14}
                        strokeWidth={1.5}
                        aria-hidden="true"
                        className={isActive ? 'text-orange-400' : 'text-stone-500 group-hover:text-stone-300'}
                      />
                      {p.title}
                    </Link>
                  </li>
                );
              })}
            </ul>
          </div>
        ))}
      </nav>
    </aside>
  );
}
