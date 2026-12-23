'use client';

import { useCallback, useRef, useState } from 'react';
import { ApiClientError, apiGet, apiPost } from '@/lib/client/api';
import { usePublicConfig } from '@/lib/client/config';
import { useNeutronWallet } from '@/lib/client/keplr';
import { authInfo, burnBody, SIMULATION_GAS, txBase64, type BurnParams } from '@/lib/client/neutron-burn';
import type { BurnSimulation, BurnStatus, NeutronAccount } from '@/lib/client/types';

// A BridgeMint burn from Keplr: read the account, simulate through the server (which
// accepts only this burn), sign the simulated fee in Keplr, broadcast, then wait for the
// block. Never retried: after a failure the visitor decides.

export type BurnState =
  | { step: 'idle' }
  | { step: 'simulating' }
  | { step: 'signing' }
  | { step: 'pending'; hash: string }
  | { step: 'committed'; hash: string; messageId: string }
  | { step: 'failed'; title: string; detail: string; hash?: string };

/** How long to wait for the burn's block before handing over to the explorer. */
export const BURN_TIMEOUT_MS = 90_000;
const POLL_MS = 1_500;

function failure(err: unknown, title: string): Extract<BurnState, { step: 'failed' }> {
  if (err instanceof ApiClientError) {
    return {
      step: 'failed',
      title: err.code === 'TX_REJECTED' ? 'Checked before signing: this burn would fail' : title,
      detail: `${err.message}${err.ref ? ` (ref ${err.ref.slice(0, 8)})` : ''}`,
    };
  }
  const m = err instanceof Error ? err.message : String(err);
  if (/reject|denied|cancel/i.test(m)) return { step: 'failed', title: 'You cancelled in Keplr', detail: 'Nothing was sent.' };
  return { step: 'failed', title, detail: m };
}

export function useNeutronBurn() {
  const w = useNeutronWallet();
  const { name, feeSymbol } = usePublicConfig().neutron;
  const [state, setState] = useState<BurnState>({ step: 'idle' });
  const busy = useRef(false);

  const burn = useCallback(
    async (p: Omit<BurnParams, 'sender'>): Promise<string | null> => {
      if (busy.current) return null;
      if (!w.address || !w.pubKey) {
        setState({ step: 'failed', title: 'Connect Keplr first', detail: 'Nothing was sent.' });
        return null;
      }
      busy.current = true;
      let hash: string | undefined;
      try {
        setState({ step: 'simulating' });
        const acct = await apiGet<NeutronAccount>(`/api/v1/tusdc/neutron/accounts/${w.address}`);
        if (!acct.account) {
          setState({ step: 'failed', title: `This account has no transactions on ${name} yet`, detail: `Fund it with ${feeSymbol} for gas first.` });
          return null;
        }
        const sequence = BigInt(acct.account.sequence);
        const body = burnBody({ ...p, sender: w.address });
        // Simulation ignores the signature; the server bounds the gas and returns the fee.
        const unsigned = txBase64(
          body,
          authInfo(w.pubKey, sequence, { gasLimit: SIMULATION_GAS, amount: { denom: acct.feeDenom, amount: '0' } }),
          new Uint8Array(64),
        );
        const sim = await apiPost<BurnSimulation>('/api/v1/tusdc/neutron/simulate', { tx: unsigned });
        setState({ step: 'signing' });
        const signed = await w.sign({
          bodyBytes: body,
          authInfoBytes: authInfo(w.pubKey, sequence, { gasLimit: BigInt(sim.gasLimit), amount: sim.fee }),
          accountNumber: BigInt(acct.account.number),
        });
        const sent = await apiPost<{ hash: string }>('/api/v1/tusdc/neutron/broadcast', {
          tx: txBase64(signed.bodyBytes, signed.authInfoBytes, signed.signature),
        });
        hash = sent.hash;
        setState({ step: 'pending', hash });
        const deadline = Date.now() + BURN_TIMEOUT_MS;
        while (Date.now() < deadline) {
          await new Promise((r) => setTimeout(r, POLL_MS));
          const s = await apiGet<BurnStatus>(`/api/v1/tusdc/neutron/txs/${hash}`).catch((err: unknown) => {
            // A failed status read is not a failed burn: keep waiting until the deadline.
            if (err instanceof ApiClientError && err.retryable) return null;
            throw err;
          });
          if (s?.status === 'committed') {
            setState({ step: 'committed', hash, messageId: s.messageId });
            return s.messageId;
          }
          if (s?.status === 'failed') {
            setState({ step: 'failed', title: 'The burn failed on-chain', detail: s.log, hash });
            return null;
          }
        }
        setState({
          step: 'failed',
          title: 'Sent, but not in a block yet',
          detail: 'Check the transaction before trying again, so it is not sent twice.',
          hash,
        });
        return null;
      } catch (err) {
        setState(
          hash
            ? { step: 'failed', title: 'Sent, but not confirmed yet', detail: 'Check the transaction before trying again, so it is not sent twice.', hash }
            : failure(err, 'The burn could not be sent'),
        );
        return null;
      } finally {
        busy.current = false;
      }
    },
    [w, name, feeSymbol],
  );

  return { state, burn, reset: () => setState({ step: 'idle' }) };
}
