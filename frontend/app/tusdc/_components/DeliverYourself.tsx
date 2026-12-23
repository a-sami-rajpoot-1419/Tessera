'use client';

import { useState } from 'react';
import { decodeFunctionData, isAddress, type Hex } from 'viem';
import { Notice } from '@/components/ui/Notice';
import { TxStatus } from '@/components/ui/TxStatus';
import { TesseraInboxAbi } from '@/lib/abi/TesseraInbox';
import { ApiClientError, apiGet } from '@/lib/client/api';
import { appHref, usePublicConfig } from '@/lib/client/config';
import type { Delivery, TransferDetail } from '@/lib/client/types';
import { useSepoliaWrite, useWallet } from '@/lib/client/wallet';

const panel = 'rounded-xl border border-stone-800 bg-stone-900 p-5.5';
const title = 'm-0 font-mono text-[11px] font-normal tracking-[0.15em] text-stone-400';
const button =
  'mt-3.5 min-h-11 w-full rounded-lg p-3 text-sm font-semibold disabled:cursor-not-allowed disabled:bg-stone-800 disabled:font-normal disabled:text-stone-400';

/**
 * Executes a provable Neutron → Sepolia transfer from the visitor's own wallet: the server
 * rebuilds the ICS23 proof at the light client's latest finalized height and returns the
 * TesseraInbox.execute call; the wallet simulates it before asking to sign. The executor's
 * fee goes to whoever executes, so the visitor keeps it.
 */
export function DeliverYourself({ transfer, onDelivered }: { transfer: TransferDetail; onDelivered: () => void }) {
  const cfg = usePublicConfig();
  const cosmos = cfg.neutron.name;
  const evm = useWallet();
  const tx = useSepoliaWrite();
  const [fetching, setFetching] = useState(false);
  const [problem, setProblem] = useState<{ title: string; detail: string } | null>(null);

  if (transfer.direction === 'sepolia-to-neutron') {
    return (
      <section className={panel}>
        <h2 className={title}>DELIVER IT YOURSELF</h2>
        <p className="mt-2.5 text-sm leading-relaxed text-stone-300">
          Transfers to {cosmos} are delivered by executors with a Merkle-Patricia proof of the lock. Delivery from this page covers{' '}
          {cosmos} → Sepolia; anyone can run an executor for this direction.
        </p>
        <a href={appHref(cfg, 'network', '/onboard')} className="mt-2.5 inline-block text-sm">
          Run a relayer →
        </a>
      </section>
    );
  }

  const executed = transfer.stage === 'executed';
  const provable = transfer.stage === 'provable';
  const busy = fetching || ['switching', 'simulating', 'signing', 'pending'].includes(tx.state.step);

  const deliver = async () => {
    setProblem(null);
    tx.reset();
    if (!evm.account) {
      await evm.connect();
      return;
    }
    setFetching(true);
    let d: Delivery;
    try {
      d = await apiGet<Delivery>(`/api/v1/tusdc/transfers/${transfer.id}/delivery`);
    } catch (err) {
      setProblem({
        title: 'Could not build the proof',
        detail: err instanceof ApiClientError ? `${err.message}${err.ref ? ` (ref ${err.ref.slice(0, 8)})` : ''}` : 'Unknown error.',
      });
      return;
    } finally {
      setFetching(false);
    }
    if (d.status === 'executed') {
      onDelivered();
      return;
    }
    if (d.status === 'frozen') {
      setProblem({ title: `The ${cosmos} light client is frozen`, detail: 'No transfer can be proven until it is recovered.' });
      return;
    }
    if (d.status === 'waiting') {
      setProblem({
        title: 'Not provable yet',
        detail: `The proof needs a finalized ${cosmos} header at height ${d.needsHeight} or above; the latest is ${d.finalizedHeight}.`,
      });
      return;
    }
    if (d.status !== 'ready') {
      setProblem({ title: 'Relayers deliver this one', detail: d.reason });
      return;
    }
    if (d.chainId !== cfg.sepolia.chainId || !isAddress(d.to)) {
      setProblem({ title: 'The proof is for another deployment', detail: 'Reload the page and try again.' });
      return;
    }
    // The server sent calldata; decoding it checks it is an execute call before the wallet
    // simulates it.
    const call = decodeFunctionData({ abi: TesseraInboxAbi, data: d.data as Hex });
    if (call.functionName !== 'execute') {
      setProblem({ title: 'Unexpected call from the server', detail: 'Nothing was sent.' });
      return;
    }
    const receipt = await tx.send({ address: d.to, abi: TesseraInboxAbi, functionName: 'execute', args: call.args });
    if (receipt) onDelivered();
  };

  return (
    <section className={panel}>
      <h2 className={title}>DELIVER IT YOURSELF</h2>
      <p className="mt-2.5 text-sm leading-relaxed text-stone-300">
        If no executor picks it up, submit the proof from your own wallet once the stage is “provable”. You pay gas and keep the
        fee.
      </p>
      {executed ? (
        <button type="button" disabled className={button}>
          Already executed
        </button>
      ) : (
        <button
          type="button"
          disabled={!provable || busy}
          onClick={() => void deliver()}
          className={`${button} bg-orange-500 text-stone-900 hover:bg-orange-400`}
        >
          {fetching ? 'Building the proof…' : !provable ? 'Waits for a finalized header' : evm.account ? 'Deliver from my wallet' : 'Connect a wallet to deliver'}
        </button>
      )}
      <div className="mt-3 space-y-3" aria-live="polite">
        {problem && (
          <Notice tone="warn" title={problem.title}>
            {problem.detail}
          </Notice>
        )}
        <TxStatus state={tx.state} done="Delivered from your wallet" />
      </div>
    </section>
  );
}
