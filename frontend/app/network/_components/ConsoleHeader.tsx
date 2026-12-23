'use client';

import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { appHref, consolePath, usePublicConfig } from '@/lib/client/config';
import { cn } from '@/lib/utils';
import { WalletButton } from '@/components/ui/WalletButton';

export const CONSOLE_NAV = [
  { path: '', label: 'Overview' },
  { path: '/relayers', label: 'Relayers' },
  { path: '/headers', label: 'Headers' },
  { path: '/bonds', label: 'Bonds & slashing' },
  { path: '/attack', label: 'Attack demo' },
  { path: '/onboard', label: 'Onboard' },
] as const;

export function ConsoleHeader() {
  const cfg = usePublicConfig();
  const here = consolePath(usePathname() ?? '');
  return (
    <header className="border-b border-stone-800">
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:p-3">
        Skip to content
      </a>
      <div className="mx-auto flex max-w-[1232px] flex-wrap items-center justify-between gap-4 px-6 py-3.5">
        <Link href={appHref(cfg, 'network')} className="flex items-baseline gap-2.5 text-stone-100 hover:text-stone-100">
          <span className="font-display text-2xl">Tessera</span>
          <span className="font-mono text-[11px] tracking-[0.2em] text-orange-400">NETWORK</span>
        </Link>
        <nav aria-label="Console" className="flex flex-wrap gap-1 text-[15px]">
          {CONSOLE_NAV.filter((n) => n.path !== '/attack' || cfg.attackDemo).map((n) => {
            const active = n.path === '' ? here === '' : here === n.path || here.startsWith(`${n.path}/`);
            return (
              <Link
                key={n.path}
                href={appHref(cfg, 'network', n.path)}
                aria-current={active ? 'page' : undefined}
                className={cn(
                  'rounded-md px-3.5 py-2',
                  active ? 'bg-stone-900 text-stone-100' : 'text-stone-300 hover:text-orange-400',
                )}
              >
                {n.label}
              </Link>
            );
          })}
        </nav>
        <div className="flex items-center gap-4">
          <a href={appHref(cfg, 'tusdc')} className="text-sm">
            tUSDC app ↗
          </a>
          <WalletButton />
        </div>
      </div>
    </header>
  );
}
