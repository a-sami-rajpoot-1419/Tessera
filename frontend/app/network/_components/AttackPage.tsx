'use client';

import Link from 'next/link';
import { useState } from 'react';
import { Button } from '@/components/ui/Button';
import { Hash } from '@/components/ui/Hash';
import { Freshness, LiveError } from '@/components/ui/LiveNote';
import { Notice } from '@/components/ui/Notice';
import { Eyebrow, Panel, SectionRule } from '@/components/ui/Section';
import { useNow } from '@/components/ui/use-now';
import { ApiClientError, apiPost } from '@/lib/client/api';
import { appHref, sepoliaTxUrl, useCosmosName, usePublicConfig } from '@/lib/client/config';
import { count, countdown, dateTime, duration, eth, short } from '@/lib/client/format';
import { useLive } from '@/lib/client/live';
import type { AttackState, NetworkOverview } from '@/lib/client/types';
import { cn } from '@/lib/utils';
import { operatorName, useRelayers } from './operators';
import { Turnstile } from './Turnstile';

type Enabled = Extract<AttackState, { enabled: true }>;
type Latest = NonNullable<Enabled['latest']>;

export function AttackPage() {
  const cosmos = useCosmosName();
  const live = useLive<AttackState>('/api/v1/network/attack', 4_000);
  const ov = useLive<NetworkOverview>('/api/v1/network/overview', 30_000);
  const b = ov.data?.params.bonds;
  const w = ov.data?.params.lightClient.challengeWindowSeconds;
  const s = live.data;
  return (
    <>
      <Eyebrow>ATTACK DEMO</Eyebrow>
      <h1 className="mt-2.5 font-display text-5xl text-stone-100">Forge a header. Watch it get caught.</h1>
      <p className="mt-4 max-w-3xl leading-relaxed text-stone-300">
        One click makes a real attacker act on Sepolia. It takes a {cosmos} header, corrupts one validator’s signature and
        submits it with its own bond{b ? ` of ${eth(b.minBondWei)}` : ''} at stake. The watchers know nothing about this
        page. They have {w === undefined ? 'one challenge window' : duration(w)} to prove the signature false and take the
        bond.
      </p>
      <div className="mt-8 space-y-3">
        <LiveError live={live} what="the attack demo" />
      </div>
      {live.loading && <div aria-hidden="true" className="skeleton mt-4 h-40 rounded-[10px]" />}
      {s && !s.enabled && (
        <Notice tone="info" title="Not enabled on this site" className="mt-4">
          This deployment does not run the attacker’s service. The slash history shows any header that was forged here.
        </Notice>
      )}
      {s?.enabled && (
        <>
          <Launch state={s} onQueued={live.retry} />
          <div className="mt-11">
            <SectionRule label="LATEST ATTACK">
              <Freshness live={live} source="index + Sepolia" />
            </SectionRule>
            {s.latest ? (
              <Timeline latest={s.latest} attacker={s.attacker} />
            ) : (
              <p className="mt-4 rounded-[10px] border border-stone-800 bg-stone-900 p-6 text-stone-400">
                Nobody has asked for a forged header yet.
              </p>
            )}
          </div>
        </>
      )}
    </>
  );
}

function Launch({ state, onQueued }: { state: Enabled; onQueued: () => void }) {
  const now = useNow();
  const [step, setStep] = useState<'idle' | 'checking' | 'sending'>('idle');
  const [failure, setFailure] = useState<string | null>(null);
  const wait = state.nextAt ? countdown(state.nextAt, now) : null;
  const blocked = !state.online
    ? 'The attacker’s service is not running right now.'
    : wait
      ? null
      : !state.funded
        ? 'The attacker has no bond to lose at the moment. It deposits a new one after each attack while its test ETH lasts.'
        : null;

  const send = async (token: string) => {
    setStep('sending');
    try {
      await apiPost('/api/v1/network/attack', { token });
      onQueued();
    } catch (err) {
      setFailure(err instanceof ApiClientError ? err.message : 'The request could not be sent.');
    }
    setStep('idle');
  };

  return (
    <Panel className="mt-4 p-7">
      <div className="flex flex-wrap items-center gap-x-6 gap-y-4">
        <Button
          disabled={step !== 'idle' || blocked !== null || wait !== null}
          onClick={() => {
            setFailure(null);
            setStep('checking');
          }}
        >
          {step === 'sending' ? 'Sending…' : 'Forge a header'}
        </Button>
        <p className="text-sm text-stone-400" role="status">
          {blocked ??
            (wait ? (
              <>
                The next attack opens in{' '}
                <span className="font-mono text-stone-100" data-source="index:attack_requests">
                  {wait}
                </span>
                .
              </>
            ) : (
              'You need no wallet. The attacker pays.'
            ))}
        </p>
      </div>
      {step === 'checking' && (
        <div className="mt-5">
          <Turnstile
            siteKey={state.siteKey}
            onToken={(t) => void send(t)}
            onError={() => {
              setStep('idle');
              setFailure('The human check could not be completed. An ad blocker may be stopping it.');
            }}
            onExpire={() => {
              setStep('idle');
              setFailure('The human check timed out. Start it again.');
            }}
          />
        </div>
      )}
      {failure && (
        <Notice tone="warn" title="No attack was started" className="mt-5">
          {failure}
        </Notice>
      )}
      <p className="mt-5 text-sm leading-relaxed text-stone-400">
        Every attack costs the attacker a bond, so all visitors share one every{' '}
        <span data-source="index:attack_limits">{duration(state.cooldownSeconds)}</span>, up to{' '}
        <span data-source="index:attack_limits">{count(state.perDay)}</span> a day. The header is genuine apart from that
        signature, so the bridge would be unharmed even if every watcher slept.
      </p>
    </Panel>
  );
}

function Timeline({ latest, attacker }: { latest: Latest; attacker: string | null }) {
  const cfg = usePublicConfig();
  const now = useNow();
  const { byAddress } = useRelayers(30_000);
  const h = latest.header;
  const failed = latest.stage === 'failed';
  const status = h?.status ?? 'pending';
  const left = h && status === 'pending' ? countdown(h.deadline, now) : null;
  const caught = h?.status === 'rejected';
  const seconds = h?.resolvedAt ? Math.round((Date.parse(h.resolvedAt) - Date.parse(h.submittedAt)) / 1000) : null;
  const relayer = (a: string) => (
    <Link href={appHref(cfg, 'network', `/relayers/${a}`)} className="font-mono">
      {operatorName(byAddress, a) ?? short(a)}
    </Link>
  );
  return (
    <ol className="mt-4 space-y-3" aria-live="polite">
      <Row done title="A visitor asked for a forged header">
        {dateTime(latest.requestedAt)}
      </Row>
      <Row
        done={latest.tx !== null}
        bad={failed}
        title={failed ? 'The attacker did not manage to submit one' : latest.tx ? 'Forged header submitted' : 'The attacker is forging it'}
      >
        {latest.tx && (
          <>
            {latest.height !== null && (
              <span className="font-mono" data-source="index:attack_requests.height">
                #{count(latest.height)}
              </span>
            )}
            {attacker && <> by {relayer(attacker)}</>} · <Hash value={latest.tx} href={sepoliaTxUrl(cfg, latest.tx)} />
          </>
        )}
        {failed && 'Nothing reached Sepolia, and no bond was lost.'}
        {!latest.tx && !failed && 'It fetches the newest header, breaks a signature and waits for a Sepolia block.'}
      </Row>
      {!failed && (
        <Row
          done={caught}
          bad={h !== null && status !== 'pending' && !caught}
          title={
            caught
              ? `Caught${seconds === null ? '' : ` ${duration(seconds)} later`}. The bond is gone.`
              : h && status !== 'pending'
                ? `Not challenged: the header is ${status}`
                : 'Watchers are checking every signature'
          }
        >
          {caught && h.challenger && h.resolvedTx && (
            <>
              Signature {h.challengedIndex === null ? '' : count(h.challengedIndex)} was proven false by{' '}
              {relayer(h.challenger)} · <Hash value={h.resolvedTx} href={sepoliaTxUrl(cfg, h.resolvedTx)} />
              {!h.final && <span className="text-stone-500"> · block not final yet</span>}
              <div className="mt-1">
                Half the bond went to that watcher, half was burned.{' '}
                <Link href={appHref(cfg, 'network', '/bonds')}>See every slash</Link>
              </div>
            </>
          )}
          {left && (
            <>
              <span className="font-mono text-stone-100">{left}</span> left in the challenge window.
            </>
          )}
        </Row>
      )}
    </ol>
  );
}

function Row({ done, bad, title, children }: { done?: boolean; bad?: boolean; title: string; children?: React.ReactNode }) {
  return (
    <li className="flex gap-4 rounded-[10px] border border-stone-800 bg-stone-900 p-5">
      <span
        aria-hidden="true"
        className={cn('font-mono leading-6', bad ? 'text-red-400' : done ? 'text-emerald-400' : 'text-amber-400')}
      >
        {bad ? '✕' : done ? '✓' : '◷'}
      </span>
      <div className="min-w-0 flex-1">
        <div className="font-medium text-stone-100">{title}</div>
        <div className="mt-1 text-sm leading-relaxed text-stone-400">{children}</div>
      </div>
    </li>
  );
}
