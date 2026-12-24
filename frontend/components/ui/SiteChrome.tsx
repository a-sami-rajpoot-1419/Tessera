'use client';

import Link from 'next/link';
import { AUTHOR } from '@/lib/author';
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
          <Link className="rounded-md px-3.5 py-2 text-stone-300 hover:text-orange-400" href="/about">
            About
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
  // From an app's own host, these pages are on the main one.
  const site = (path: string) => `${cfg.links.site}${path}`;
  const link = 'inline-flex min-h-6 items-center';
  return (
    <footer className="mx-auto mt-24 w-full max-w-[1232px] border-t border-stone-800 px-6 py-7 text-sm text-stone-400">
      <div className="flex flex-wrap justify-between gap-x-10 gap-y-5">
        <p className="m-0">
          Built by{' '}
          <a href={AUTHOR.portfolio} rel="author noopener">
            {AUTHOR.name}
          </a>
        </p>
        <nav aria-label="Author" className="flex flex-wrap gap-x-5 gap-y-2">
          <a className={link} href={site('/about')}>About</a>
          <a className={link} href={AUTHOR.github} rel="me noopener">GitHub</a>
          <a className={link} href={AUTHOR.linkedin} rel="me noopener">LinkedIn</a>
          <a className={link} href={AUTHOR.x} rel="me noopener">X</a>
          <a className={link} href={`mailto:${AUTHOR.email}`}>Email</a>
        </nav>
      </div>
      <div className="mt-5 flex flex-wrap justify-between gap-x-10 gap-y-3">
        <span className="font-mono text-xs tracking-[0.15em]">
          TESSERA · {cfg.env.toUpperCase()} ONLY · NO REAL FUNDS
        </span>
        <nav aria-label="Project" className="flex flex-wrap gap-x-5 gap-y-2">
          <a className={link} href={REPO_URL} rel="noopener">Source</a>
          <a className={link} href={`${REPO_URL}/blob/main/docs/security-review.md`} rel="noopener">Security</a>
          <a className={link} href={site('/docs/licensing')}>License: Apache-2.0, with credit</a>
        </nav>
      </div>
    </footer>
  );
}
