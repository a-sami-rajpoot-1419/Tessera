'use client';

import { Hash } from '@/components/ui/Hash';
import { Notice } from '@/components/ui/Notice';
import { neutronTxUrl, usePublicConfig } from '@/lib/client/config';
import type { BurnState } from './useNeutronBurn';

/** One line per step of a Keplr burn, and the outcome. */
export function BurnStatusNotice({ state }: { state: BurnState }) {
  const cfg = usePublicConfig();
  const tx = (hash: string) => <Hash value={hash} href={neutronTxUrl(cfg, hash)} />;
  switch (state.step) {
    case 'idle':
      return null;
    case 'simulating':
      return <Notice tone="wait" title="Checking the burn">Simulating it on {cfg.neutron.name} first, so a failure costs nothing.</Notice>;
    case 'signing':
      return <Notice tone="wait" title="Waiting for your signature">Approve the burn in Keplr.</Notice>;
    case 'pending':
      return <Notice tone="wait" title="Sent · waiting for a block">{tx(state.hash)}</Notice>;
    case 'committed':
      return <Notice tone="ok" title={`Burned on ${cfg.neutron.name}`}>{tx(state.hash)}</Notice>;
    case 'failed':
      return (
        <Notice tone="error" title={state.title}>
          {state.detail}
          {state.hash && <span className="ml-1">{tx(state.hash)}</span>}
        </Notice>
      );
  }
}
