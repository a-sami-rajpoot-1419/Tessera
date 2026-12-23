'use client';

import Link from 'next/link';
import { appHref, usePublicConfig } from '@/lib/client/config';
import { REPO_URL } from '@/lib/client/links';
import { LogoMark } from './Logo';

export function SiteHeader() {
  const cfg = usePublicConfig();
  return (
    <header className="border-b border-stone-800">
      <div className="mx-auto flex max-w-[1232px] flex-wrap items-center justify-between gap-4 px-6 py-4">
        <Link href="/" className="flex items-center gap-2.5 text-stone-100 hover:text-stone-100">
          <LogoMark />
          <span className="font-display text-2xl">Tessera</span>
        </Link>
        <nav aria-label="Main" className="flex flex-wrap gap-1 text-[15px]">
          <a className="rounded-md px-3.5 py-2 text-stone-300 hover:text-orange-400" href={appHref(cfg, 'network')}>
            Network
          </a>
          <a className="rounded-md px-3.5 py-2 text-stone-300 hover:text-orange-400" href={appHref(cfg, 'tusdc')}>
            tUSDC
          </a>
          <Link className="rounded-md px-3.5 py-2 text-stone-300 hover:text-orange-400" href="/docs">
            Docs
          </Link>
          <Link className="rounded-md px-3.5 py-2 text-stone-300 hover:text-orange-400" href="/benchmark">
            Benchmarks
          </Link>
          <a className="rounded-md px-3.5 py-2 text-stone-300 hover:text-orange-400" href={REPO_URL} rel="noreferrer noopener">
            GitHub
          </a>
        </nav>
        <span className="font-mono text-xs tracking-[0.15em] text-stone-400" data-source={cfg.source}>
          SEPOLIA · {cfg.neutron.name.toUpperCase()} · {cfg.env.toUpperCase()}
        </span>
      </div>
    </header>
  );
}

export function SiteFooter() {
  const cfg = usePublicConfig();
  return (
    <footer className="mx-auto mt-24 flex w-full max-w-[1232px] flex-wrap justify-between gap-3 border-t border-stone-800 px-6 py-7 text-sm text-stone-400">
      <span className="font-mono text-xs tracking-[0.15em]">
        TESSERA · {cfg.env.toUpperCase()} ONLY · NO REAL FUNDS
      </span>
      <span className="flex gap-5">
        <a href={`${REPO_URL}/blob/main/docs/security-review.md`} rel="noreferrer noopener">
          Security
        </a>
        <a href={REPO_URL} rel="noreferrer noopener">
          GitHub
        </a>
      </span>
    </footer>
  );
}
