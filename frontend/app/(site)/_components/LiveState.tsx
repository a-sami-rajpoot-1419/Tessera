'use client';

import { count, duration, units } from '@/lib/client/format';
import { useCosmosName } from '@/lib/client/config';
import { useLive } from '@/lib/client/live';
import type { NetworkOverview, TusdcOverview } from '@/lib/client/types';
import { Freshness, LiveError } from '@/components/ui/LiveNote';
import { SectionRule } from '@/components/ui/Section';
import { Stat, StatRow } from '@/components/ui/Stat';

export function LiveState() {
  const net = useLive<NetworkOverview>('/api/v1/network/overview', 10_000);
  const tusdc = useLive<TusdcOverview>('/api/v1/tusdc/overview', 15_000);
  const n = net.data;
  const t = tusdc.data;
  const cosmos = useCosmosName();
  const lc = n?.params.lightClient;
  const eth = n?.ethLightClient;
  const backing = t?.backing;
  const dec = t?.token.decimals;
  return (
    <section aria-labelledby="live-state" className="mx-auto max-w-[1232px] px-6 pt-18">
      <SectionRule label="LIVE PROTOCOL STATE" id="live-state">
        <Freshness live={net} source="read from the chains" />
      </SectionRule>
      <div className="mt-5 space-y-3">
        <LiveError live={net} what="the network state" />
        <LiveError live={tusdc} what="the tUSDC backing" />
      </div>
      <div className="mt-5">
        <StatRow busy={net.loading || tusdc.loading}>
          <Stat
            label={`${cosmos.toUpperCase()} HEADER ON SEPOLIA`}
            loading={net.loading}
            value={lc ? `#${count(lc.latestHeight)}` : null}
            note={lc ? (lc.frozen ? 'client frozen, delivery paused' : 'latest finalized height') : 'unavailable'}
            tone={lc?.frozen ? 'bad' : 'muted'}
            source="sepolia:TendermintLightClient.latestHeight"
          />
          <Stat
            label={`SEPOLIA SLOT ON ${cosmos.toUpperCase()}`}
            loading={net.loading}
            value={eth ? count(eth.finalizedSlot) : null}
            note={
              eth
                ? `period ${count(eth.period)} · next committee ${eth.nextCommitteeKnown ? 'known' : 'not yet known'}`
                : 'unavailable'
            }
            source="neutron:eth-light-client.store"
          />
          <Stat
            label="CHALLENGE WINDOW"
            loading={net.loading}
            value={lc ? duration(lc.challengeWindowSeconds) : null}
            note={<span className="font-mono text-xs break-all">TendermintLightClient.challengeWindow()</span>}
            source="sepolia:TendermintLightClient.challengeWindow"
          />
          <Stat
            label="SUPPLY INVARIANT"
            loading={tusdc.loading}
            value={
              backing && dec !== undefined
                ? `${units(backing.lockedOnSepolia, dec)} ≥ ${units(backing.wrappedOnNeutron, dec)}`
                : null
            }
            note={
              backing
                ? backing.holds
                  ? `locked on Sepolia ≥ minted on ${cosmos}`
                  : `VIOLATED: more minted on ${cosmos} than locked on Sepolia`
                : 'unavailable'
            }
            tone={backing ? (backing.holds ? 'ok' : 'bad') : 'muted'}
            source="sepolia:BridgeVault balance, neutron:bridge-mint supply"
          />
        </StatRow>
      </div>
    </section>
  );
}
