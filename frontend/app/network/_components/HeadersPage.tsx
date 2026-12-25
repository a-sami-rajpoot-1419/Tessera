'use client';

import { useState } from 'react';
import { ListBox, PAGE_ROWS } from '@/components/ui/ListBox';
import { Freshness, LiveError } from '@/components/ui/LiveNote';
import { Eyebrow, SectionRule } from '@/components/ui/Section';
import { duration } from '@/lib/client/format';
import { useCosmosName } from '@/lib/client/config';
import { useLive } from '@/lib/client/live';
import type { HeadersResponse, NetworkOverview } from '@/lib/client/types';
import { cn } from '@/lib/utils';
import { HeadersTable } from './HeadersTable';
import { historyLabel, SepoliaUnread } from './history';
import { useRelayers } from './operators';

const FILTERS = [
  { value: null, label: 'All' },
  { value: 'pending', label: 'Challengeable' },
  { value: 'finalized', label: 'Finalized' },
  { value: 'rejected', label: 'Rejected' },
  { value: 'discarded', label: 'Discarded' },
  { value: 'misbehaviour', label: 'Misbehaviour' },
] as const;

export function HeadersPage() {
  const cosmos = useCosmosName();
  const [status, setStatus] = useState<(typeof FILTERS)[number]['value']>(null);
  const [page, setPage] = useState(0);
  const live = useLive<HeadersResponse>(
    `/api/v1/network/headers?limit=${PAGE_ROWS}&offset=${page * PAGE_ROWS}${status ? `&status=${status}` : ''}`,
    5_000,
  );
  const ov = useLive<NetworkOverview>('/api/v1/network/overview', 30_000);
  const { byAddress } = useRelayers(30_000);
  const w = ov.data?.params.lightClient.challengeWindowSeconds;
  return (
    <>
      <Eyebrow>{cosmos.toUpperCase()} HEADERS ON SEPOLIA</Eyebrow>
      <h1 className="mt-2.5 font-display text-5xl text-stone-100">Every header, and what became of it.</h1>
      <p className="mt-4 max-w-3xl leading-relaxed text-stone-300">
        A bonded relayer submits a {cosmos} header with its validator signatures. Sepolia checks everything except the
        signatures at once; for the next {w === undefined ? 'challenge window' : duration(w)} any watcher can prove one
        signature invalid on-chain, which rejects the header and slashes the submitter. Unchallenged, it is finalized and
        messages can be proven against it.
      </p>
      <div role="group" aria-label="Filter by status" className="mt-8 flex flex-wrap gap-2">
        {FILTERS.map((f) => (
          <button
            key={f.label}
            type="button"
            aria-pressed={status === f.value}
            onClick={() => {
              setStatus(f.value);
              setPage(0);
            }}
            className={cn(
              'min-h-11 rounded-full border px-4 text-sm',
              status === f.value ? 'border-orange-400 text-stone-100' : 'border-stone-700 text-stone-400 hover:text-stone-100',
            )}
          >
            {f.label}
          </button>
        ))}
      </div>
      <div className="mt-8">
        <SectionRule label="HEADERS · NEWEST FIRST">
          <Freshness live={live} source={historyLabel(live.data?.sepoliaLive)} />
        </SectionRule>
        <div className="mt-4 space-y-3">
          <LiveError live={live} what="the headers" />
          <SepoliaUnread sepoliaLive={live.data?.sepoliaLive} />
          {live.loading && <div aria-hidden="true" className="skeleton h-40 rounded-[10px]" />}
          {live.data && live.data.headers.length === 0 && page === 0 && (
            <p className="rounded-[10px] border border-stone-800 bg-stone-900 p-6 text-stone-400">
              {status ? 'No header has this status.' : `No ${cosmos} header has been submitted to Sepolia yet.`}
            </p>
          )}
          {live.data && (live.data.headers.length > 0 || page > 0) && (
            <ListBox
              label="Headers"
              page={page}
              rows={live.data.headers.length}
              hasMore={live.data.hasMore}
              onPage={setPage}
              busy={live.turning}
            >
              <HeadersTable headers={live.data.headers} windowSeconds={w ?? null} relayers={byAddress} />
            </ListBox>
          )}
        </div>
      </div>
    </>
  );
}
