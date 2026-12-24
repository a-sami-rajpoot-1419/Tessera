'use client';

import { useCallback, useRef, useState } from 'react';
import { ApiClientError, apiGet, apiPost } from '@/lib/client/api';
import { usePublicConfig } from '@/lib/client/config';
import { isKeplrRejection, useNeutronWallet } from '@/lib/client/keplr';
import { settleBurn } from '@/lib/client/burn-outcome';
import { authInfo, burnBody, SIMULATION_GAS, txBase64, txHash, type BurnParams } from '@/lib/client/neutron-burn';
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

const DO_NOT_RESEND = 'It may still go through. Check the transaction before trying again, so you do not burn twice.';

const withRef = (err: ApiClientError) => `${err.message}${err.ref ? ` (ref ${err.ref.slice(0, 8)})` : ''}`;

function failure(err: unknown, title: string): Extract<BurnState, { step: 'failed' }> {
  if (err instanceof ApiClientError) {
    return {
      step: 'failed',
      title: err.code === 'TX_REJECTED' ? 'Checked before signing: this burn would fail' : title,
      detail: withRef(err),
    };
  }
  if (isKeplrRejection(err)) return { step: 'failed', title: 'You cancelled in Keplr', detail: 'Nothing was sent.' };
  return { step: 'failed', title, detail: err instanceof Error ? err.message : String(err) };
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
        const tx = txBase64(signed.bodyBytes, signed.authInfoBytes, signed.signature);
        const sent = txHash(tx);
        hash = sent;
        setState({ step: 'pending', hash: sent });
        const end = await settleBurn({
          broadcast: () => apiPost('/api/v1/tusdc/neutron/broadcast', { tx }),
          status: () => apiGet<BurnStatus>(`/api/v1/tusdc/neutron/txs/${sent}`),
        });
        switch (end.result) {
          case 'committed':
            setState({ step: 'committed', hash: sent, messageId: end.messageId });
            return end.messageId;
          case 'failed':
            setState({ step: 'failed', title: 'The burn failed on-chain', detail: end.log, hash: sent });
            return null;
          case 'refused':
            setState({ step: 'failed', title: 'The burn was refused', detail: `Nothing was burned. ${withRef(end.error)}` });
            return null;
          case 'unknown':
            setState({ step: 'failed', title: 'Not confirmed yet', detail: DO_NOT_RESEND, hash: sent });
            return null;
        }
      } catch (err) {
        setState(
          hash
            ? { step: 'failed', title: 'Not confirmed yet', detail: DO_NOT_RESEND, hash }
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
