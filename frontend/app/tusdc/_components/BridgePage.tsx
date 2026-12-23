'use client';

import { useState } from 'react';
import { LiveError } from '@/components/ui/LiveNote';
import { useCosmosName } from '@/lib/client/config';
import { units, duration, count } from '@/lib/client/format';
import { useLive } from '@/lib/client/live';
import type { NetworkOverview, TusdcOverview } from '@/lib/client/types';
import { BridgeCard, type Direction } from './BridgeCard';

function Tile({ label, children, source, loading }: { label: string; children: React.ReactNode; source: string; loading: boolean }) {
  return (
    <div className="rounded-lg border border-stone-800 bg-stone-900 p-3.5">
      <div className="font-mono text-[11px] text-stone-400">{label}</div>
      {loading ? (
        <div aria-hidden="true" className="skeleton mt-2 h-6 w-20 rounded" />
      ) : (
        <div className="mt-1.5 font-mono text-lg text-stone-100" data-source={source}>
          {children}
        </div>
      )}
    </div>
  );
}

export function BridgePage() {
  const ov = useLive<TusdcOverview>('/api/v1/tusdc/overview', 10_000);
  const net = useLive<NetworkOverview>('/api/v1/network/overview', 10_000);
  const cosmos = useCosmosName();
  const [direction, setDirection] = useState<Direction>('sepolia-to-neutron');
  const o = ov.data;
  const n = net.data;
  const n2s = o?.latency.neutronToSepolia;
  // The destination's bucket is the one a transfer in this direction consumes.
  const dest = o ? (direction === 'sepolia-to-neutron' ? o.limits.neutron : o.limits.sepolia) : null;

  return (
    <div className="flex flex-wrap items-start gap-10">
      <section className="min-w-0 flex-[1_1_420px]">
        <div className="font-mono text-[11px] tracking-[0.2em] text-orange-400">— THE FIRST APP ON TESSERA —</div>
        <h1 className="mt-4 font-display text-5xl leading-[1.02] text-stone-100 sm:text-[64px]">
          Move tUSDC between
          <br />
          <span className="text-orange-400 italic">Sepolia and {cosmos}.</span>
        </h1>
        <p className="mt-5 max-w-[520px] text-[17px] leading-relaxed text-stone-300">
          Locked on Sepolia, minted on {cosmos}, and back. Every transfer is proven against the other chain’s consensus; no relayer
          can mint on its own.
        </p>
        <div className="mt-7 grid max-w-[520px] grid-cols-2 gap-3">
          <Tile label="CHALLENGE WINDOW" source={n?.params.source ?? 'sepolia'} loading={net.loading}>
            {n ? duration(n.params.lightClient.challengeWindowSeconds) : '—'}
          </Tile>
          <Tile label={`MEASURED ${cosmos.toUpperCase()} → SEPOLIA`} source={o?.latency.source ?? 'index'} loading={ov.loading}>
            {n2s && n2s.p50Seconds !== null ? (
              <>
                {duration(n2s.p50Seconds)} <span className="text-xs text-stone-400">median, n={count(n2s.samples)}</span>
              </>
            ) : (
              <span className="text-sm text-stone-400">no transfers yet</span>
            )}
          </Tile>
          <Tile label="RATE LIMIT LEFT" source={o?.limits.source ?? 'contracts'} loading={ov.loading}>
            {o && dest ? (
              <>
                {units(dest.available, o.token.decimals, 0)}{' '}
                <span className="text-xs text-stone-400">of {units(dest.capacity, o.token.decimals, 0)} / h</span>
              </>
            ) : (
              '—'
            )}
          </Tile>
          <Tile label="MAX FEE" source={o?.limits.source ?? 'contracts'} loading={ov.loading}>
            {o ? `${100 / o.limits.feeCapDivisor}% of amount` : '—'}
          </Tile>
        </div>
        <div className="mt-4 max-w-[520px] space-y-3">
          <LiveError live={ov} what="the bridge figures" />
          <LiveError live={net} what="the light-client state" />
        </div>
      </section>
      <BridgeCard overview={o} network={n} direction={direction} onDirection={setDirection} />
    </div>
  );
}
