'use client';

import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { WalletButton } from '@/components/ui/WalletButton';
import { appHref, appPath, usePublicConfig } from '@/lib/client/config';
import { cn } from '@/lib/utils';
import { NeutronWalletButton } from './NeutronWalletButton';

export const TUSDC_NAV = [
  { path: '', label: 'Bridge' },
  { path: '/transfers', label: 'My transfers' },
  { path: '/faucet', label: 'Faucet' },
] as const;

export function TusdcHeader() {
  const cfg = usePublicConfig();
  const here = appPath('tusdc', usePathname() ?? '');
  return (
    <header className="border-b border-stone-800">
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:p-3">
        Skip to content
      </a>
      <div className="mx-auto flex max-w-[1232px] flex-wrap items-center justify-between gap-4 px-6 py-3.5">
        <Link href={appHref(cfg, 'tusdc')} className="flex items-center gap-2.5 text-stone-100 hover:text-stone-100">
          <span className="font-display text-2xl">Tessera</span>
          <span className="rounded bg-orange-500 px-2 py-0.5 font-mono text-[11px] tracking-[0.15em] text-stone-900">tUSDC</span>
        </Link>
        <nav aria-label="tUSDC" className="flex flex-wrap gap-1 text-[15px]">
          {TUSDC_NAV.map((n) => {
            const active = n.path === '' ? here === '' : here === n.path || here.startsWith(`${n.path}/`);
            return (
              <Link
                key={n.path}
                href={appHref(cfg, 'tusdc', n.path)}
                aria-current={active ? 'page' : undefined}
                className={cn('rounded-md px-3.5 py-2', active ? 'bg-stone-900 text-stone-100' : 'text-stone-300 hover:text-orange-400')}
              >
                {n.label}
              </Link>
            );
          })}
        </nav>
        <div className="flex flex-wrap items-center gap-3">
          <a href={appHref(cfg, 'network')} className="text-sm text-stone-300">
            Network console ↗
          </a>
          <WalletButton />
          <NeutronWalletButton />
        </div>
      </div>
    </header>
  );
}
