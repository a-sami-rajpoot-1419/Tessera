'use client';

import { Hash } from '@/components/ui/Hash';
import { Notice } from '@/components/ui/Notice';
import { sepoliaTxUrl, usePublicConfig } from '@/lib/client/config';
import type { TxState } from '@/lib/client/wallet';

/** One line per step of a wallet transaction, and the outcome. */
export function TxStatus({ state, done }: { state: TxState; done: string }) {
  const cfg = usePublicConfig();
  switch (state.step) {
    case 'idle':
      return null;
    case 'switching':
      return <Notice tone="wait" title="Switching network">Approve the network switch in your wallet.</Notice>;
    case 'simulating':
      return <Notice tone="wait" title="Checking the transaction">Simulating it first, so a revert costs nothing.</Notice>;
    case 'signing':
      return <Notice tone="wait" title="Waiting for your signature">Confirm the transaction in your wallet.</Notice>;
    case 'pending':
      return (
        <Notice tone="wait" title="Sent · waiting for a block">
          <Hash value={state.hash} href={sepoliaTxUrl(cfg, state.hash)} />
        </Notice>
      );
    case 'confirmed':
      return (
        <Notice tone="ok" title={done}>
          <Hash value={state.hash} href={sepoliaTxUrl(cfg, state.hash)} />
        </Notice>
      );
    case 'failed':
      return (
        <Notice tone="error" title={state.title}>
          {state.detail}
          {state.errorName && <span className="font-mono"> · {state.errorName}</span>}
          {state.hash && (
            <span className="ml-1">
              <Hash value={state.hash} href={sepoliaTxUrl(cfg, state.hash)} />
            </span>
          )}
        </Notice>
      );
  }
}
