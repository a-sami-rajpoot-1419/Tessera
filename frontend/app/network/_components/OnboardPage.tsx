'use client';

import { useId, useState, useSyncExternalStore } from 'react';
import { formatEther } from 'viem';
import { Button } from '@/components/ui/Button';
import { LiveError } from '@/components/ui/LiveNote';
import { Eyebrow } from '@/components/ui/Section';
import { appHref, usePublicConfig } from '@/lib/client/config';
import { count, duration, eth, short } from '@/lib/client/format';
import { REPO_URL } from '@/lib/client/links';
import { parseEvmAddress } from '@/lib/client/evm-address';
import { useLive } from '@/lib/client/live';
import { OPERATOR_NAME, ROLE_INFO, ROLES, relayerEnv, runCommands, type Role } from '@/lib/client/onboard';
import { ADDRESS_MAX_CHARS, AMOUNT_MAX_CHARS } from '@/lib/client/tusdc';
import type { NetworkOverview, RelayerDetail } from '@/lib/client/types';
import { useSepoliaWrite, useWallet } from '@/lib/client/wallet';
import { BondManagerAbi } from '@/lib/abi/BondManager';
import { cn } from '@/lib/utils';
import { parseEthInput } from './amount';
import { TxStatus } from '@/components/ui/TxStatus';
import { useWalletBalance } from './useWalletBalance';

const card = 'rounded-xl border border-stone-800 bg-stone-900 p-7 scroll-mt-6';
const label = 'font-mono text-[11px] tracking-[0.15em] text-stone-400';

function Step({ n, title, done, children }: { n: number; title: string; done: boolean; children: React.ReactNode }) {
  return (
    <section id={`step-${n}`} aria-labelledby={`step-${n}-title`} className={card}>
      <div className={label}>
        STEP {n} {done && <span className="text-emerald-400">· DONE</span>}
      </div>
      <h2 id={`step-${n}-title`} className="mt-2 font-display text-3xl text-stone-100">
        {title}
      </h2>
      {children}
    </section>
  );
}

function Download({ name, href, text, children }: { name: string; href?: string; text?: string; children: React.ReactNode }) {
  // A file built in the browser (relayer.env) is offered through a data: URL; the
  // manifest is served by the API with the same content anyone can fetch.
  const url = href ?? `data:text/plain;charset=utf-8,${encodeURIComponent(text ?? '')}`;
  return (
    <a
      href={url}
      download={name}
      className="inline-flex min-h-11 items-center rounded-lg border border-stone-700 px-4 text-stone-100 hover:border-orange-400 hover:text-stone-100"
    >
      {children}
    </a>
  );
}

function CopyButton({ text }: { text: string }) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
  return (
    <Button
      variant="secondary"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setState('copied');
        } catch {
          setState('failed');
        }
        window.setTimeout(() => setState('idle'), 2000);
      }}
    >
      {state === 'copied' ? 'Copied' : state === 'failed' ? 'Copy blocked: select the text' : 'Copy'}
    </Button>
  );
}

type Check = { state: 'ok' | 'wait' | 'todo'; text: React.ReactNode; note?: React.ReactNode };

function CheckRow({ c }: { c: Check }) {
  const glyph = { ok: '✓', wait: '◷', todo: '○' }[c.state];
  const cls = { ok: 'text-emerald-400', wait: 'text-amber-400', todo: 'text-stone-500' }[c.state];
  return (
    <li className="flex gap-3">
      <span aria-hidden="true" className={cn('font-mono', cls)}>
        {glyph}
      </span>
      <span>
        <span className="sr-only">{c.state === 'ok' ? 'Done: ' : c.state === 'wait' ? 'Waiting: ' : 'Not yet: '}</span>
        {c.text}
        {c.note && <span className="text-stone-400"> · {c.note}</span>}
      </span>
    </li>
  );
}

const never = () => () => {};
/** This site's address: empty in the server's HTML, which the browser then fills in. */
const useOrigin = () => useSyncExternalStore(never, () => window.location.origin, () => '');

export function OnboardPage() {
  const cfg = usePublicConfig();
  const wallet = useWallet();
  const tx = useSepoliaWrite();
  const ids = { name: useId(), amount: useId(), addr: useId() };
  const [roles, setRoles] = useState<Role[]>(['watcher', 'executor']);
  const [chosen, setChosen] = useState(false);
  const [operator, setOperator] = useState('');
  const [amount, setAmount] = useState('');
  const [amountError, setAmountError] = useState<string | null>(null);
  const [typedAddress, setTypedAddress] = useState('');

  const ov = useLive<NetworkOverview>('/api/v1/network/overview', 30_000);
  const minBond = ov.data ? BigInt(ov.data.params.bonds.minBondWei) : null;
  const parsedAddress = parseEvmAddress(typedAddress.trim() || wallet.account || '');
  const address = 'address' in parsedAddress ? parsedAddress.address : '';
  const validAddress = address !== '';
  const me = useLive<RelayerDetail>(validAddress ? `/api/v1/network/relayers/${address}?limit=20` : null, 5_000);
  const balance = useWalletBalance(tx.state.step);

  const bonded = me.data ? BigInt(me.data.bond.balanceWei) - BigInt(me.data.bond.withdrawingWei) : null;
  const report = me.data?.report ?? null;
  const acted = me.data?.activity.items.some((a) => !a.kind.startsWith('bond_')) ?? false;
  const nameOk = OPERATOR_NAME.test(operator);
  const reportUrl = useOrigin();
  const envText = relayerEnv({ roles, operator: nameOk ? operator : 'your-name', env: cfg.env, network: cfg.network, reportUrl });

  const done = {
    // The suggested roles count once the visitor changed them or went on to the next step.
    roles: roles.length > 0 && (chosen || nameOk),
    bond: bonded !== null && minBond !== null && bonded >= minBond,
    config: nameOk,
    run: report !== null,
    live: report !== null && report.online && bonded !== null && minBond !== null && bonded >= minBond,
  };
  const steps = [
    { n: 1, title: 'Choose roles', done: done.roles },
    { n: 2, title: 'Bond', done: done.bond },
    { n: 3, title: 'Configure', done: done.config },
    { n: 4, title: 'Run', done: done.run },
    { n: 5, title: 'Verify it is live', done: done.live },
  ];

  const deposit = async () => {
    const p = parseEthInput(amount || (minBond !== null ? formatEther(minBond) : ''));
    if ('error' in p) {
      setAmountError(p.error);
      return;
    }
    setAmountError(null);
    if (await tx.send({ address: cfg.sepolia.contracts.bondManager, abi: BondManagerAbi, functionName: 'deposit', value: p.wei })) {
      me.retry();
    }
  };
  const parsed = amount ? parseEthInput(amount) : null;
  const covers = parsed && 'wei' in parsed && minBond ? parsed.wei / minBond : null;
  const busy = ['switching', 'simulating', 'signing', 'pending'].includes(tx.state.step);

  const checks: Check[] = [
    {
      state: done.bond ? 'ok' : validAddress ? 'wait' : 'todo',
      text: (
        <>
          Bond ≥ minimum bond <span className="font-mono text-stone-400">BondManager.accountOf</span>
        </>
      ),
      note: bonded !== null && minBond !== null ? `${eth(bonded)} of ${eth(minBond)}` : undefined,
    },
    {
      state: report?.online ? 'ok' : validAddress ? 'wait' : 'todo',
      text: <>Signed report from {report ? <span className="font-mono">{report.operator}</span> : 'your relayer'}</>,
      note: report
        ? report.online
          ? `roles ${report.roles.join(', ')}`
          : 'its last report is too old: is it still running?'
        : validAddress
          ? 'waiting… checks every 5 s'
          : 'enter the relayer address below',
    },
    {
      state: acted ? 'ok' : report ? 'wait' : 'todo',
      text: 'First on-chain action',
      note: acted ? 'see its activity' : 'appears once there is work for its roles: a header, a message or an update',
    },
  ];

  return (
    <>
      <Eyebrow>ONBOARD A RELAYER</Eyebrow>
      <h1 className="mt-2.5 font-display text-5xl text-stone-100">Run a relayer in five steps.</h1>
      <p className="mt-4 max-w-3xl leading-relaxed text-stone-300">
        Anyone can relay. Your keys never touch this site: a bond deposit is signed in your wallet, and the relayer reads
        its keys from its own environment.
      </p>
      <div className="mt-4">
        <LiveError live={ov} what="the bond parameters" />
      </div>

      <div className="mt-9 flex flex-wrap items-start gap-8">
        <nav aria-label="Steps" className="lg:sticky lg:top-6 w-full max-w-[300px] flex-[1_1_260px]">
          <ol className="m-0 flex list-none flex-col gap-1 p-0">
            {steps.map((s) => (
              <li key={s.n}>
                <a
                  href={`#step-${s.n}`}
                  className={cn(
                    'flex min-h-11 items-center gap-3 rounded-lg px-3.5 py-2.5',
                    s.done ? 'text-stone-300' : 'text-stone-400',
                    'hover:bg-stone-900 hover:text-stone-100',
                  )}
                >
                  <span
                    className={cn(
                      'inline-flex h-6 w-6 items-center justify-center rounded-full border font-mono text-xs',
                      s.done ? 'border-emerald-700 text-emerald-400' : 'border-stone-700',
                    )}
                    aria-hidden="true"
                  >
                    {s.done ? '✓' : s.n}
                  </span>
                  {s.title}
                  {s.done && <span className="sr-only"> (done)</span>}
                </a>
              </li>
            ))}
          </ol>
        </nav>

        <div className="flex min-w-0 flex-[3_1_560px] flex-col gap-6">
          <Step n={1} title="Pick what your relayer does." done={done.roles}>
            <fieldset className="mt-5">
              <legend className="sr-only">Roles</legend>
              <div className="grid gap-3">
                {ROLES.map((r) => {
                  const on = roles.includes(r);
                  return (
                    <label
                      key={r}
                      className={cn(
                        'flex cursor-pointer gap-3 rounded-lg border p-4',
                        on ? 'border-orange-400/60 bg-stone-950' : 'border-stone-800',
                      )}
                    >
                      <input
                        type="checkbox"
                        className="mt-1 h-4 w-4 accent-orange-500"
                        checked={on}
                        onChange={() => {
                          setChosen(true);
                          setRoles(on ? roles.filter((x) => x !== r) : ROLES.filter((x) => x === r || roles.includes(x)));
                        }}
                      />
                      <span>
                        <span className="font-mono text-stone-100">{r}</span>
                        <span className="mt-1 block text-sm text-stone-400">{ROLE_INFO[r].summary}</span>
                      </span>
                    </label>
                  );
                })}
              </div>
            </fieldset>
            {roles.length === 0 && (
              <p role="alert" className="mt-3 text-sm text-red-400">
                Choose at least one role.
              </p>
            )}
            <p className="mt-4 text-sm text-stone-400">
              A second, independent watcher is the most useful thing a new operator can run: the challenge window is safe
              as long as one honest watcher is live.
            </p>
          </Step>

          <Step n={2} title="Bond ETH so your reports count." done={done.bond}>
            <p className="mt-3 leading-relaxed text-stone-300">
              This console lists a relayer, and accepts its reports, only while its address holds the minimum bond.
              {roles.includes('header-relay') && (
                <>
                  {' '}
                  You chose <span className="font-mono">header-relay</span>: each header you submit locks one minimum
                  bond until it is finalized or rejected, and a forged one loses it.
                </>
              )}
            </p>
            <dl className="mt-5 grid grid-cols-2 gap-4 sm:grid-cols-4">
              <div>
                <dt className={label}>MIN BOND</dt>
                <dd className="mt-1 font-mono" data-source="sepolia:BondManager.minBond">
                  {minBond !== null ? eth(minBond) : '—'}
                </dd>
              </div>
              <div>
                <dt className={label}>THIS ADDRESS</dt>
                <dd className="mt-1 font-mono" data-source="sepolia:BondManager.accountOf">
                  {bonded !== null ? eth(bonded) : '—'}
                </dd>
              </div>
              <div>
                <dt className={label}>WITHDRAWAL DELAY</dt>
                <dd className="mt-1 font-mono" data-source="sepolia:BondManager.withdrawalDelay">
                  {ov.data ? duration(ov.data.params.bonds.withdrawalDelaySeconds) : '—'}
                </dd>
              </div>
              <div>
                <dt className={label}>WALLET BALANCE</dt>
                <dd className="mt-1 font-mono" data-source="wallet:eth_getBalance">
                  {balance !== null ? eth(balance) : '—'}
                </dd>
              </div>
            </dl>
            <p className="mt-5 text-sm leading-relaxed text-stone-400">
              The bond belongs to the address that deposits it, so deposit from the relayer&apos;s own key
              (RELAYER_EVM_PRIVATE_KEY). If that key is not in a browser wallet, deposit from your server instead:{' '}
              <code className="font-mono text-stone-300">
                ./tessera bond deposit --wei {minBond !== null ? minBond.toString() : '<min bond in wei>'}
              </code>
            </p>
            {wallet.account ? (
              <form
                className="mt-5"
                onSubmit={(e) => {
                  e.preventDefault();
                  void deposit();
                }}
              >
                <label htmlFor={ids.amount} className={label}>
                  DEPOSIT (ETH) FROM {short(wallet.account)}
                </label>
                <div className="mt-2 flex flex-wrap gap-2.5">
                  <input
                    id={ids.amount}
                    inputMode="decimal"
                    maxLength={AMOUNT_MAX_CHARS}
                    autoComplete="off"
                    placeholder={minBond !== null ? formatEther(minBond) : ''}
                    value={amount}
                    onChange={(e) => setAmount(e.target.value)}
                    aria-invalid={amountError ? true : undefined}
                    className="min-h-11 flex-[1_1_200px] rounded-lg border border-stone-700 bg-stone-950 px-3.5 font-mono text-lg text-stone-100"
                  />
                  <Button type="submit" disabled={busy}>
                    Deposit {parsed && 'wei' in parsed ? eth(parsed.wei) : 'the minimum'}
                  </Button>
                </div>
                {amountError && (
                  <p role="alert" className="mt-2 text-sm text-red-400">
                    {amountError}
                  </p>
                )}
                <p className="mt-2 text-sm text-stone-400">
                  {covers !== null && `Covers ${count(Number(covers))} concurrent header(s). `}Simulated before your wallet
                  opens, so a revert costs nothing.
                </p>
                <div className="mt-3">
                  <TxStatus state={tx.state} done="Bond deposited" />
                </div>
              </form>
            ) : (
              <p className="mt-5 text-sm text-stone-300">Connect a wallet (top right) to deposit from this page.</p>
            )}
          </Step>

          <Step n={3} title="Write the relayer’s configuration." done={done.config}>
            <p className="mt-3 text-stone-300">
              The console writes everything except secrets. Fill in the empty lines on your server.
            </p>
            <label htmlFor={ids.name} className={cn(label, 'mt-5 block')}>
              OPERATOR NAME
            </label>
            <input
              id={ids.name}
              value={operator}
              onChange={(e) => setOperator(e.target.value.toLowerCase())}
              maxLength={63}
              placeholder="your-name"
              autoComplete="off"
              aria-invalid={operator !== '' && !nameOk ? true : undefined}
              aria-describedby={`${ids.name}-hint`}
              className="mt-2 min-h-11 w-full max-w-sm rounded-lg border border-stone-700 bg-stone-950 px-3.5 font-mono text-stone-100"
            />
            <p id={`${ids.name}-hint`} className={cn('mt-1.5 text-sm', operator !== '' && !nameOk ? 'text-red-400' : 'text-stone-400')}>
              Lower-case letters, digits and dashes, up to 63 characters. Shown in this console.
            </p>
            <pre className="mt-4 overflow-x-auto rounded-lg border border-stone-800 bg-stone-950 p-4 font-mono text-[13px] leading-relaxed text-stone-300">
              {envText}
            </pre>
            <div className="mt-3 flex flex-wrap gap-2.5">
              <Download name="relayer.env" text={envText}>
                Download relayer.env
              </Download>
              <CopyButton text={envText} />
              <Download name={`${cfg.network}.json`} href="/api/v1/protocol/deployment">
                Download deployment manifest
              </Download>
            </div>
          </Step>

          <Step n={4} title="Build and start it." done={done.run}>
            <p className="mt-3 text-stone-300">
              On your server, with Go and a Postgres database for the relayer&apos;s state:
            </p>
            <pre className="mt-4 overflow-x-auto rounded-lg border border-stone-800 bg-stone-950 p-4 font-mono text-[13px] leading-relaxed text-stone-300">
              {runCommands(REPO_URL, cfg.network, roles)}
            </pre>
            <p className="mt-3 text-sm text-stone-400">
              It checks its whole configuration before starting and names every problem at once. See the{' '}
              <a href={`${REPO_URL}/blob/main/docs/run-a-relayer.md`} rel="noreferrer noopener">
                relayer guide
              </a>{' '}
              for the roles, metrics and health checks.
            </p>
          </Step>

          <Step n={5} title="Check that it is live." done={done.live}>
            <label htmlFor={ids.addr} className={cn(label, 'mt-5 block')}>
              RELAYER ADDRESS (THE EVM KEY&apos;S)
            </label>
            <input
              id={ids.addr}
              value={typedAddress}
              onChange={(e) => setTypedAddress(e.target.value)}
              placeholder={wallet.account ?? '0x…'}
              autoComplete="off"
              maxLength={ADDRESS_MAX_CHARS}
              spellCheck={false}
              className="mt-2 min-h-11 w-full max-w-xl rounded-lg border border-stone-700 bg-stone-950 px-3.5 font-mono text-stone-100"
            />
            {typedAddress.trim() !== '' && 'error' in parsedAddress && (
              <p role="alert" className="mt-1.5 text-sm text-red-400">
                {parsedAddress.error}
              </p>
            )}
            <div className="mt-4">
              <LiveError live={me} what="your relayer’s status" />
            </div>
            <ul className="mt-4 flex list-none flex-col gap-3 p-0 text-stone-200">
              {checks.map((c, i) => (
                <CheckRow key={i} c={c} />
              ))}
            </ul>
            {done.live && validAddress && (
              <a href={appHref(cfg, 'network', `/relayers/${address}`)} className="mt-5 inline-block">
                Open your relayer&apos;s page →
              </a>
            )}
          </Step>
        </div>
      </div>
    </>
  );
}
