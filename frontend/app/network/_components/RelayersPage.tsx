'use client';

import Link from 'next/link';
import { useState } from 'react';
import { ListBox, PAGE_ROWS } from '@/components/ui/ListBox';
import { Freshness, LiveError } from '@/components/ui/LiveNote';
import { Eyebrow, SectionRule } from '@/components/ui/Section';
import { appHref, usePublicConfig } from '@/lib/client/config';
import { count, duration } from '@/lib/client/format';
import { useLive } from '@/lib/client/live';
import type { NetworkOverview } from '@/lib/client/types';
import { useRelayers } from './operators';
import { RelayersTable } from './RelayersTable';

export function RelayersPage() {
  const cfg = usePublicConfig();
  const { live } = useRelayers(10_000);
  const ov = useLive<NetworkOverview>('/api/v1/network/overview', 10_000);
  const relayers = live.data?.relayers;
  const [asked, setPage] = useState(0);
  // The list can shrink while a late page is open.
  const page = Math.min(asked, Math.max(0, Math.ceil((relayers?.length ?? 0) / PAGE_ROWS) - 1));
  const shown = relayers?.slice(page * PAGE_ROWS, (page + 1) * PAGE_ROWS) ?? [];
  const online = relayers?.filter((r) => r.online).length;
  return (
    <>
      <Eyebrow>RELAYERS</Eyebrow>
      <h1 className="mt-2.5 font-display text-5xl text-stone-100">Every relayer that reports to this network.</h1>
      <p className="mt-4 max-w-3xl leading-relaxed text-stone-300">
        A relayer is listed once it sends a report signed by its bonded Sepolia key. It counts as online while its last
        report is {ov.data ? `under ${duration(ov.data.relayers.onlineWithinSeconds)} old` : 'recent'}. Sync is what it
        last reported against the chain heads now; bonds are read from <span className="font-mono">BondManager</span>.
      </p>
      <div className="mt-10">
        <SectionRule label={online === undefined ? 'RELAYERS' : `RELAYERS · ${count(online)} ONLINE OF ${count(relayers?.length ?? 0)}`}>
          <Freshness live={live} source="signed reports and bonds" />
        </SectionRule>
        <div className="mt-4 space-y-3">
          <LiveError live={live} what="the relayers" />
          {live.loading && <div aria-hidden="true" className="skeleton h-40 rounded-[10px]" />}
          {relayers && relayers.length === 0 && (
            <div className="rounded-[10px] border border-stone-800 bg-stone-900 p-8 text-center">
              <div className="font-display text-3xl">No relayers yet</div>
              <p className="mt-2 text-stone-400">No bonded relayer has sent a signed report on this network.</p>
              <Link href={appHref(cfg, 'network', '/onboard')}>Run the first one →</Link>
            </div>
          )}
          {relayers && relayers.length > 0 && (
            <ListBox
              label="Relayers"
              page={page}
              rows={shown.length}
              hasMore={(page + 1) * PAGE_ROWS < relayers.length}
              onPage={setPage}
            >
              <RelayersTable
                relayers={shown}
                heads={{ sepolia: ov.data?.index.sepolia.head ?? null, neutron: ov.data?.index.neutron.head ?? null }}
              />
            </ListBox>
          )}
        </div>
      </div>
    </>
  );
}
