'use client';

import Link from 'next/link';
import { Freshness, LiveError } from '@/components/ui/LiveNote';
import { Eyebrow, SectionRule } from '@/components/ui/Section';
import { Stat, StatRow } from '@/components/ui/Stat';
import { useNow } from '@/components/ui/use-now';
import { appHref, usePublicConfig } from '@/lib/client/config';
import { count, countdown, duration, eth } from '@/lib/client/format';
import { useLive } from '@/lib/client/live';
import type { HeadersResponse, NetworkOverview } from '@/lib/client/types';
import { HeadersTable } from './HeadersTable';
import { SepoliaUnread } from './history';
import { useRelayers } from './operators';
import { RelayersTable } from './RelayersTable';

export function Overview() {
  const cfg = usePublicConfig();
  const now = useNow();
  const ov = useLive<NetworkOverview>('/api/v1/network/overview', 5_000);
  const { live: rel, byAddress } = useRelayers(10_000);
  const hdr = useLive<HeadersResponse>('/api/v1/network/headers?limit=5', 5_000);
  const pend = useLive<HeadersResponse>('/api/v1/network/headers?status=pending&limit=50', 5_000);

  const o = ov.data;
  const relayers = rel.data?.relayers;
  const watchersOnline = relayers?.filter((r) => r.online && r.roles.includes('watcher')).length;
  const nextDeadline = pend.data?.headers
    .map((h) => h.deadline)
    .filter((d) => Date.parse(d) > now)
    .sort()[0];
  const closesIn = nextDeadline ? countdown(nextDeadline, now) : null;

  return (
    <>
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <Eyebrow>NETWORK OVERVIEW</Eyebrow>
          <h1 className="mt-2.5 font-display text-5xl text-stone-100 sm:text-[56px]">Who is keeping the bridge honest.</h1>
        </div>
        <Link
          href={appHref(cfg, 'network', '/onboard')}
          className="rounded-lg bg-orange-500 px-4.5 py-3 font-semibold text-stone-900 hover:bg-orange-400 hover:text-stone-900"
        >
          Run a relayer →
        </Link>
      </div>

      <div className="mt-6 space-y-3">
        <LiveError live={ov} what="the network overview" />
        <SepoliaUnread sepoliaLive={o?.sepoliaLive} />
        {o?.params.lightClient.frozen && (
          <div role="alert" className="rounded-[10px] border border-red-900 bg-stone-900 p-4 text-stone-200">
            <strong>The Tendermint light client is frozen.</strong> Conflicting headers or its guardian stopped it, so
            {cfg.neutron.name} → Sepolia delivery is paused until the owner recovers the client.
          </div>
        )}
      </div>

      <div className="mt-6">
        <StatRow busy={ov.loading}>
          <Stat
            label="RELAYERS ONLINE"
            loading={ov.loading}
            value={o ? count(o.relayers.online) : null}
            suffix={o ? `of ${count(o.relayers.reporting)}` : undefined}
            note={o ? `signed report within ${duration(o.relayers.onlineWithinSeconds)}` : 'unavailable'}
            source="index:relayer_reports"
          />
          <Stat
            label="WATCHERS ONLINE"
            loading={rel.loading}
            value={watchersOnline === undefined ? null : count(watchersOnline)}
            note={
              watchersOnline === undefined
                ? 'unavailable'
                : watchersOnline > 0
                  ? '≥ 1 watcher checks every header'
                  : 'none reporting: forged headers rely on unlisted watchers'
            }
            tone={watchersOnline === undefined ? 'muted' : watchersOnline > 0 ? 'ok' : 'bad'}
            source="index:relayer_reports.roles"
          />
          <Stat
            label="PENDING HEADERS"
            loading={ov.loading}
            value={o ? count(o.headers.pending) : null}
            note={
              o
                ? closesIn
                  ? `next window closes in ${closesIn}`
                  : o.headers.pending > 0
                    ? 'windows closed · awaiting finalize'
                    : 'none in a challenge window'
                : 'unavailable'
            }
            tone={closesIn ? 'wait' : 'muted'}
            source="index:tm_headers"
          />
          <Stat
            label="SLASHES (ALL TIME)"
            loading={ov.loading}
            value={o ? count(o.slashing.count) : null}
            note={o ? `${eth(o.slashing.toChallengersWei)} to challengers · ${eth(o.slashing.burnedWei)} burned` : 'unavailable'}
            source="index:bond_events(slashed)"
          />
        </StatRow>
      </div>

      <div className="mt-11">
        <SectionRule label="RELAYERS">
          <Freshness live={rel} source="signed reports and bonds" />
        </SectionRule>
        <div className="mt-4 space-y-3">
          <LiveError live={rel} what="the relayers" />
          {rel.loading && <div aria-hidden="true" className="skeleton h-32 rounded-[10px]" />}
          {relayers && relayers.length === 0 && (
            <div className="rounded-[10px] border border-stone-800 bg-stone-900 p-8 text-center">
              <div className="font-display text-3xl">No relayers yet</div>
              <p className="mt-2 text-stone-400">No bonded relayer has sent a signed report on this network.</p>
              <Link href={appHref(cfg, 'network', '/onboard')}>Run the first one →</Link>
            </div>
          )}
          {relayers && relayers.length > 0 && (
            <div className="overflow-x-auto rounded-[10px] border border-stone-800 bg-stone-900">
              <RelayersTable
                relayers={relayers.slice(0, 10)}
                heads={{ sepolia: o?.index.sepolia.head ?? null, neutron: o?.index.neutron.head ?? null }}
              />
            </div>
          )}
        </div>
      </div>

      <div className="mt-11">
        <SectionRule label={`${cfg.neutron.name.toUpperCase()} HEADERS ON SEPOLIA`}>
          <Link href={appHref(cfg, 'network', '/headers')} className="font-sans text-sm">
            All headers →
          </Link>
        </SectionRule>
        <div className="mt-4 space-y-3">
          <LiveError live={hdr} what="the headers" />
          {hdr.loading && <div aria-hidden="true" className="skeleton h-32 rounded-[10px]" />}
          {hdr.data && hdr.data.headers.length === 0 && (
            <p className="rounded-[10px] border border-stone-800 bg-stone-900 p-6 text-stone-400">
              No {cfg.neutron.name} header has been submitted to Sepolia yet.
            </p>
          )}
          {hdr.data && hdr.data.headers.length > 0 && (
            <div className="overflow-x-auto rounded-[10px] border border-stone-800 bg-stone-900">
              <HeadersTable
                headers={hdr.data.headers}
                windowSeconds={o?.params.lightClient.challengeWindowSeconds ?? null}
                relayers={byAddress}
              />
            </div>
          )}
        </div>
      </div>

      {o && <IndexLag o={o} />}
    </>
  );
}

/** Says when the index trails the chains, since history and counts come from it. */
function IndexLag({ o }: { o: NetworkOverview }) {
  const lagging = (['sepolia', 'neutron'] as const).filter((c) => o.index[c].indexedTo === null || (o.index[c].behind ?? 0) > 0);
  const parts = lagging.map((c) => {
    const s = o.index[c];
    return s.indexedTo === null ? `${c}: not indexed yet` : `${c}: ${count(s.behind ?? 0)} blocks behind`;
  });
  return (
    <p className="mt-8 font-mono text-xs text-stone-500" data-source="index cursors vs chain heads">
      Index: {parts.length ? parts.join(' · ') : 'at the chain heads'}. Counts and history come from the index
      {o.sepoliaLive && ' and the Sepolia blocks above it'}; parameters and bonds are read from the chains.
    </p>
  );
}
