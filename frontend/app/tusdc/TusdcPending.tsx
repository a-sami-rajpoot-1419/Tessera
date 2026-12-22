'use client';

import { Notice } from '@/components/ui/Notice';
import { Eyebrow } from '@/components/ui/Section';
import { appHref, usePublicConfig } from '@/lib/client/config';

export function TusdcPending() {
  const cfg = usePublicConfig();
  return (
    <>
      <Eyebrow>THE FIRST APP</Eyebrow>
      <h1 className="mt-2.5 font-display text-5xl">tUSDC bridge</h1>
      <Notice tone="info" title="The bridge interface ships in the next release" className="mt-8 max-w-2xl">
        The contracts and the transfer API are live on this deployment. Until the interface is out, the{' '}
        <a href={appHref(cfg, 'network')}>network console</a> shows the relayers delivering transfers, and the landing
        page shows the supply backing.
      </Notice>
    </>
  );
}
