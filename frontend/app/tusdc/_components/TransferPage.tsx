'use client';

import Link from 'next/link';
import { Hash } from '@/components/ui/Hash';
import { LiveError } from '@/components/ui/LiveNote';
import { Notice } from '@/components/ui/Notice';
import { useNow } from '@/components/ui/use-now';
import { appHref, neutronTxUrl, sepoliaTxUrl, usePublicConfig } from '@/lib/client/config';
import { clock, countdown, duration, short, units } from '@/lib/client/format';
import { useLive } from '@/lib/client/live';
import type { TransferDetail, TusdcOverview } from '@/lib/client/types';
import { cn } from '@/lib/utils';
import { operatorName, useRelayers } from '@/app/network/_components/operators';
import { DeliverYourself } from './DeliverYourself';

type StageState = 'done' | 'active' | 'todo';

function Stage({ state, title, last, children }: { state: StageState; title: string; last?: boolean; children?: React.ReactNode }) {
  return (
    <li className="flex gap-4">
      <div className="flex flex-col items-center">
        <span
          aria-hidden="true"
          className={cn(
            'grid size-7 place-items-center rounded-full text-[13px]',
            state === 'done' && 'bg-emerald-950 text-emerald-300',
            state === 'active' && 'border border-amber-700 text-amber-400',
            state === 'todo' && 'border border-stone-700 text-stone-500',
          )}
        >
          {state === 'done' ? '✓' : state === 'active' ? '◷' : '○'}
        </span>
        {!last && <span aria-hidden="true" className={cn('min-h-10 w-0.5 flex-1', state === 'done' ? 'bg-emerald-800' : 'bg-stone-800')} />}
      </div>
      <div className={cn(!last && 'pb-5.5')}>
        <div className={cn('text-base', state === 'todo' ? 'text-stone-400' : 'text-stone-100')}>
          {title}
          <span className="sr-only"> ({state === 'done' ? 'done' : state === 'active' ? 'in progress' : 'not yet'})</span>
        </div>
        {children && <div className="mt-1 text-[13px] text-stone-400">{children}</div>}
      </div>
    </li>
  );
}

const sep = <span aria-hidden="true"> · </span>;

export function TransferPage({ id }: { id: string }) {
  const cfg = usePublicConfig();
  const now = useNow();
  const t = useLive<TransferDetail>(`/api/v1/tusdc/transfers/${id}`, 5_000);
  const ov = useLive<TusdcOverview>('/api/v1/tusdc/overview', 0);
  const { byAddress } = useRelayers(30_000);
  const d = t.data;
  const decimals = ov.data?.token.decimals ?? null;
  const amt = (v: string | null) => (v === null || decimals === null ? '—' : units(v, decimals));
  const back = (
    <Link href={appHref(cfg, 'tusdc', '/transfers')} className="text-sm text-stone-400 hover:text-orange-400">
      ← My transfers
    </Link>
  );

  if (!d) {
    return (
      <div aria-busy={t.loading || undefined}>
        {back}
        <div className="mt-6 max-w-2xl">
          {t.error?.code === 'NOT_FOUND' ? (
            <div className="rounded-[10px] border border-dashed border-stone-700 p-6 text-center">
              <div className="font-display text-2xl text-stone-100">Not indexed yet</div>
              <p className="mt-2 text-sm text-stone-400">
                No transfer with ID <span className="font-mono">{short(id, 10, 8)}</span> has been indexed. A transfer sent a moment
                ago appears once its block is indexed; this page keeps checking.
              </p>
            </div>
          ) : t.error ? (
            <LiveError live={t} what="this transfer" />
          ) : (
            <div className="skeleton h-40 rounded-xl" />
          )}
        </div>
      </div>
    );
  }

  const n2s = d.direction === 'neutron-to-sepolia';
  const cosmos = cfg.neutron.name;
  const executed = d.stage === 'executed';
  const p = d.proof;
  const srcTx = n2s ? neutronTxUrl(cfg, d.sent.tx) : sepoliaTxUrl(cfg, d.sent.tx);
  const dstTx = (tx: string) => (n2s ? sepoliaTxUrl(cfg, tx) : neutronTxUrl(cfg, tx));
  const receive = d.amount !== null && d.fee !== null ? (BigInt(d.amount) - BigInt(d.fee)).toString() : null;
  const to = d.recipient ? <Hash value={d.recipient} /> : 'the recipient';

  const pill = executed
    ? {
        text: `✓ EXECUTED${d.latencySeconds !== null ? ` · ${duration(d.latencySeconds)} end to end` : ''}`,
        cls: 'border-emerald-800 text-emerald-400',
      }
    : d.stage === 'provable'
      ? { text: '◷ PROVABLE · AWAITING EXECUTION', cls: 'border-amber-800 text-amber-400' }
      : { text: '◷ IN FLIGHT', cls: 'border-amber-800 text-amber-400' };

  let stages: React.ReactNode;
  if (n2s) {
    const header = p?.kind === 'neutron-header' ? p : null;
    const left = header && header.status === 'pending' ? countdown(header.deadline, now) : null;
    const windowSeconds = header ? (Date.parse(header.deadline) - Date.parse(header.submitted.at)) / 1000 : null;
    stages = (
      <>
        <Stage state="done" title={`Burned on ${cosmos}`}>
          height {d.sent.block}
          {sep}
          {amt(d.amount)} tUSDC, fee {amt(d.fee)}
          {sep}
          <Hash value={d.sent.tx} href={srcTx} />
        </Stage>
        <Stage state={header || executed ? 'done' : 'active'} title={`${cosmos} header relayed to Sepolia`}>
          {executed && !header ? null : header ? (
            <>
              header #{header.height} by {operatorName(byAddress, header.submitter) ?? <Hash value={header.submitter} />}
              {sep}
              {clock(header.submitted.at)}
              {sep}
              <Hash value={header.submitted.tx} href={sepoliaTxUrl(cfg, header.submitted.tx)} />
            </>
          ) : (
            `Waiting for a relayer to submit a header above height ${d.sent.block}.`
          )}
        </Stage>
        <Stage
          state={header?.finalized || executed ? 'done' : header ? 'active' : 'todo'}
          title="Challenge window passed · header finalized"
        >
          {header?.finalized ? (
            <>
              {windowSeconds !== null && `${duration(windowSeconds)}, no valid challenge`}
              {sep}
              {clock(header.finalized.at)}
              {sep}
              <Hash value={header.finalized.tx} href={sepoliaTxUrl(cfg, header.finalized.tx)} />
            </>
          ) : header ? (
            left ? `Challengeable for ${left} more; any watcher can prove a bad signature until then.` : 'Window closed; waiting for anyone to finalize it.'
          ) : null}
        </Stage>
        <Stage state={executed ? 'done' : d.stage === 'provable' ? 'active' : 'todo'} title="Proven and executed on Sepolia" last>
          {d.executed ? (
            <>
              {amt(receive)} tUSDC to {to}, {amt(d.fee)} tUSDC to the executor
              {d.executed.at && (
                <>
                  {sep}
                  {clock(d.executed.at)}
                </>
              )}
              {sep}
              <Hash value={d.executed.tx} href={dstTx(d.executed.tx)} />
            </>
          ) : d.stage === 'provable' ? (
            'Provable now: an executor delivers it, or you can, from the panel beside this.'
          ) : null}
        </Stage>
      </>
    );
  } else {
    const block = p?.kind === 'sepolia-block' ? p : null;
    stages = (
      <>
        <Stage state="done" title="Locked on Sepolia">
          block {d.sent.block}
          {sep}
          {amt(d.amount)} tUSDC, fee {amt(d.fee)}
          {sep}
          <Hash value={d.sent.tx} href={srcTx} />
        </Stage>
        <Stage state={block || executed ? 'done' : 'active'} title={`Sepolia block finalized and proven to ${cosmos}`}>
          {block ? (
            <>
              block #{block.block}
              {sep}
              {clock(block.proven.at)}
              {sep}
              <Hash value={block.proven.tx} href={neutronTxUrl(cfg, block.proven.tx)} />
            </>
          ) : (
            `Waiting for Ethereum to finalize block ${d.sent.block} and an updater to prove it to ${cosmos}.`
          )}
        </Stage>
        <Stage state={executed ? 'done' : d.stage === 'provable' ? 'active' : 'todo'} title={`Proven and executed on ${cosmos}`} last>
          {d.executed ? (
            <>
              {amt(receive)} tUSDC to {to}, {amt(d.fee)} tUSDC to the executor
              {d.executed.at && (
                <>
                  {sep}
                  {clock(d.executed.at)}
                </>
              )}
              {sep}
              <Hash value={d.executed.tx} href={dstTx(d.executed.tx)} />
            </>
          ) : null}
        </Stage>
      </>
    );
  }

  return (
    <>
      {back}
      <div className="mt-3.5 flex flex-wrap items-end justify-between gap-4">
        <div className="min-w-0">
          <div className="font-mono text-[11px] tracking-[0.2em] text-stone-400">
            {n2s ? `${cosmos.toUpperCase()} → SEPOLIA` : `SEPOLIA → ${cosmos.toUpperCase()}`} · NONCE {d.nonce}
          </div>
          <h1 className="mt-2 font-display text-4xl text-stone-100 sm:text-[52px]">
            {amt(d.amount)} tUSDC, {executed ? 'delivered.' : 'on its way.'}
          </h1>
          <div className="mt-2 font-mono text-[13px] text-stone-400">
            message <Hash value={d.id} /> · watch-only link, no wallet needed
          </div>
        </div>
        <span className={cn('rounded-full border px-3 py-1.5 font-mono text-xs', pill.cls)} data-source="index">
          {pill.text}
        </span>
      </div>

      {t.error && (
        <div className="mt-6">
          <LiveError live={t} what="this transfer" />
        </div>
      )}

      {!d.sepoliaLive && d.executed === null && (
        <Notice tone="warn" title="Sepolia is not answering" className="mt-6">
          Until it does, steps on Sepolia appear here only once Ethereum has finalized them.
        </Notice>
      )}

      <div className="mt-8 flex flex-wrap items-start gap-6">
        <section className="min-w-0 flex-[999_1_560px] rounded-xl border border-stone-800 bg-stone-900 p-7" aria-labelledby="stages">
          <h2 id="stages" className="m-0 font-mono text-[11px] font-normal tracking-[0.15em] text-stone-400">
            STAGES · CHAIN BLOCK TIMES
          </h2>
          <ol className="mt-5 flex list-none flex-col p-0" data-source="index">
            {stages}
          </ol>
          {(!d.sent.final || d.executed?.final === false) && (
            <p className="mt-5 border-t border-stone-800 pt-4 text-[13px] text-stone-400" role="status">
              {d.executed ? 'The delivery' : 'The lock'} is on Sepolia, but Ethereum has not finalized it yet. Until it does, a chain
              reorganization could still undo it.
            </p>
          )}
        </section>
        <aside className="flex flex-[1_1_320px] flex-col gap-4">
          <DeliverYourself transfer={d} onDelivered={t.retry} />
          <section className="rounded-xl border border-stone-800 bg-stone-900 p-5.5">
            <h2 className="m-0 font-mono text-[11px] font-normal tracking-[0.15em] text-stone-400">SECURED BY</h2>
            <p className="mt-2.5 text-sm leading-relaxed text-stone-300">
              {n2s
                ? `${cosmos}’s validator signatures, checked optimistically on Sepolia, and an ICS23 proof of the burn against ${
                    p?.kind === 'neutron-header' ? `header #${p.height}’s` : 'a relayed header’s'
                  } app hash.`
                : `Sepolia’s sync committee signatures, checked with BLS on ${cosmos}, and a Merkle-Patricia proof of the lock against ${
                    p?.kind === 'sepolia-block' ? `block #${p.block}’s` : 'a finalized block’s'
                  } state root.`}
            </p>
            <a href={appHref(cfg, 'network')} className="mt-2.5 inline-block text-sm">
              See it in the network console →
            </a>
          </section>
        </aside>
      </div>
    </>
  );
}
