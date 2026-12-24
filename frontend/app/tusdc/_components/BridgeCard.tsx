'use client';

import { useRouter } from 'next/navigation';
import { useId, useState } from 'react';
import { parseEventLogs } from 'viem';
import { LiveError } from '@/components/ui/LiveNote';
import { Notice } from '@/components/ui/Notice';
import { TxStatus } from '@/components/ui/TxStatus';
import { BridgeVaultAbi } from '@/lib/abi/BridgeVault';
import { TUSDCAbi } from '@/lib/abi/TUSDC';
import { appHref, useCosmosName, usePublicConfig } from '@/lib/client/config';
import { short, units } from '@/lib/client/format';
import { useNeutronWallet } from '@/lib/client/keplr';
import { useLive } from '@/lib/client/live';
import { ADDRESS_MAX_CHARS, AMOUNT_MAX_CHARS, maxFee, parseAmount, parseRecipient } from '@/lib/client/tusdc';
import type { NetworkOverview, NeutronAccount, SepoliaAccount, TusdcOverview } from '@/lib/client/types';
import { useSepoliaWrite, useWallet } from '@/lib/client/wallet';
import { cn } from '@/lib/utils';
import { BurnStatusNotice } from './BurnStatusNotice';
import { useNeutronBurn } from './useNeutronBurn';

export type Direction = 'sepolia-to-neutron' | 'neutron-to-sepolia';

const DOTS = { sepolia: 'bg-blue-500', neutron: 'bg-red-500' } as const;

function ChainChip({ chain }: { chain: keyof typeof DOTS }) {
  const cosmos = useCosmosName();
  return (
    <span className="flex items-center gap-2 rounded-lg border border-stone-700 bg-stone-900 px-3 py-2 text-[15px] text-stone-100">
      <span aria-hidden="true" className={cn('size-3 rounded-full', DOTS[chain])} />
      {chain === 'sepolia' ? 'Sepolia' : cosmos}
    </span>
  );
}

function Cell({ label, children, tone }: { label: string; children: React.ReactNode; tone?: 'ok' }) {
  return (
    <div className="flex justify-between gap-2 rounded-md border border-stone-800 p-2.5">
      <span className="whitespace-nowrap text-stone-400">{label}</span>
      <span className={cn('min-w-0 text-right font-mono wrap-anywhere', tone === 'ok' && 'text-emerald-400')}>{children}</span>
    </div>
  );
}

/**
 * The bridge form. Sepolia → Neutron: approve BridgeVault for the amount, then lock (each
 * simulated in the wallet first). Neutron → Sepolia: a BridgeMint burn signed in Keplr and
 * simulated on the server first. Both go to the transfer's own page once sent.
 */
export function BridgeCard({
  overview,
  network,
  direction,
  onDirection,
}: {
  overview: TusdcOverview | undefined;
  network: NetworkOverview | undefined;
  direction: Direction;
  onDirection: (d: Direction) => void;
}) {
  const cfg = usePublicConfig();
  const cosmos = cfg.neutron.name;
  const router = useRouter();
  const evm = useWallet();
  const keplr = useNeutronWallet();
  const tx = useSepoliaWrite();
  const burn = useNeutronBurn();
  const [amountText, setAmountText] = useState('');
  const [recipientText, setRecipientText] = useState<string | null>(null);
  const [lastAction, setLastAction] = useState('Confirmed');
  const amountId = useId();
  const recipientId = useId();

  const sepAcct = useLive<SepoliaAccount>(evm.account ? `/api/v1/tusdc/sepolia/accounts/${evm.account}` : null, 15_000);
  const ntrAcct = useLive<NeutronAccount>(keplr.address ? `/api/v1/tusdc/neutron/accounts/${keplr.address}` : null, 15_000);

  const s2n = direction === 'sepolia-to-neutron';
  const from = s2n ? 'sepolia' : 'neutron';
  const to = s2n ? 'neutron' : 'sepolia';
  const decimals = overview?.token.decimals ?? null;
  const fromBalance = s2n ? (sepAcct.data?.balance ?? null) : (ntrAcct.data?.balances.wrapped ?? null);
  const toBalance = s2n ? (ntrAcct.data?.balances.wrapped ?? null) : (sepAcct.data?.balance ?? null);

  const amount = decimals === null ? null : parseAmount(amountText, decimals);
  const fee = amount !== null && overview ? maxFee(amount, overview.limits.feeCapDivisor) : null;
  const receive = amount !== null && fee !== null ? amount - fee : null;
  const recipientDefault = (s2n ? keplr.address : evm.account) ?? '';
  const recipientValue = recipientText ?? recipientDefault;
  const recipient = recipientValue ? parseRecipient(recipientValue, to, cfg.neutron, s2n ? [cfg.neutron.contracts.bridgeMint] : Object.values(cfg.sepolia.contracts)) : null;
  const allowance = sepAcct.data ? BigInt(sepAcct.data.allowance) : null;
  const needsApproval = s2n && amount !== null && allowance !== null && allowance < amount;
  const dest = overview ? (s2n ? overview.limits.neutron : overview.limits.sepolia) : null;
  const paused = overview ? overview.limits.sepolia.paused || overview.limits.neutron.paused : false;
  const frozen = network?.params.lightClient.frozen ?? false;

  const fmt = (v: string | bigint | null) => (v === null || decimals === null ? '—' : units(v, decimals));

  // Why the button cannot be pressed now, in the order a visitor fixes them.
  let blocker: string | null = null;
  if (!overview) blocker = 'Loading the bridge…';
  else if (paused) blocker = 'The bridge is paused';
  else if (frozen && !s2n) blocker = `The ${cosmos} light client is frozen`;
  else if (!amountText.trim()) blocker = 'Enter an amount';
  else if (amount === null || amount === 0n) blocker = `Enter an amount above 0, with at most ${decimals} decimals`;
  else if ((s2n ? evm.account : keplr.address) && (fromBalance === null || (s2n && allowance === null)))
    blocker = (s2n ? sepAcct : ntrAcct).error ? 'Your balance could not be read' : 'Reading your balance…';
  else if (fromBalance !== null && amount > BigInt(fromBalance)) blocker = 'More than your balance';
  else if (dest && amount > BigInt(dest.available)) blocker = 'Over the hourly bridge limit';
  else if (!recipient) blocker = 'Enter a recipient';
  else if (!recipient.ok) blocker = recipient.reason;

  const busyEvm = ['switching', 'simulating', 'signing', 'pending'].includes(tx.state.step);
  const busyBurn = ['simulating', 'signing', 'pending'].includes(burn.state.step);
  const busy = busyEvm || busyBurn;

  const goTo = (id: string) => router.push(appHref(cfg, 'tusdc', `/transfers/${id}`));

  const submit = async () => {
    if (blocker || amount === null || fee === null || !recipient?.ok) return;
    if (s2n) {
      if (recipient.chain !== 'neutron') return;
      if (needsApproval) {
        setLastAction(`Approved ${fmt(amount)} tUSDC for the bridge`);
        const r = await tx.send({
          address: cfg.sepolia.contracts.tusdc,
          abi: TUSDCAbi,
          functionName: 'approve',
          args: [cfg.sepolia.contracts.bridgeVault, amount],
        });
        if (r) sepAcct.retry();
        return;
      }
      setLastAction(`Locked ${fmt(amount)} tUSDC`);
      const receipt = await tx.send({
        address: cfg.sepolia.contracts.bridgeVault,
        abi: BridgeVaultAbi,
        functionName: 'lock',
        args: [amount, fee, recipient.length, recipient.word],
      });
      if (!receipt) return;
      const [locked] = parseEventLogs({ abi: BridgeVaultAbi, eventName: 'Locked', logs: receipt.logs }).filter(
        (l) => l.address.toLowerCase() === cfg.sepolia.contracts.bridgeVault.toLowerCase(),
      );
      if (locked) goTo(locked.args.id);
      return;
    }
    if (recipient.chain !== 'sepolia' || !overview || !ntrAcct.data) return;
    const id = await burn.burn({
      bridgeMint: cfg.neutron.contracts.bridgeMint,
      denom: overview.token.neutronDenom,
      amount,
      fee,
      recipient: recipient.address,
    });
    if (id) goTo(id);
  };

  let label: string;
  let action: (() => void) | null = null;
  const fromWalletMissing = s2n ? !evm.account : !keplr.address;
  if (fromWalletMissing) {
    label = s2n ? 'Connect a Sepolia wallet' : 'Connect Keplr';
    action = s2n ? () => void evm.connect() : () => void keplr.connect();
  } else if (blocker) {
    label = blocker;
  } else if (needsApproval) {
    label = `Approve ${fmt(amount)} tUSDC`;
    action = () => void submit();
  } else {
    label = s2n ? `Lock ${fmt(amount)} tUSDC on Sepolia` : `Burn ${fmt(amount)} tUSDC on ${cosmos}`;
    action = () => void submit();
  }

  const health = network
    ? network.params.lightClient.frozen
      ? { text: `● ${cosmos} light client frozen`, cls: 'text-red-400' }
      : { text: '● both light clients healthy', cls: 'text-emerald-400' }
    : null;

  return (
    <section
      aria-labelledby={`${amountId}-title`}
      className="w-full max-w-[480px] flex-[1_1_440px] rounded-[14px] border border-stone-800 bg-stone-900 p-6"
    >
      <div className="flex justify-between gap-3">
        <h2 id={`${amountId}-title`} className="m-0 font-mono text-[11px] font-normal tracking-[0.2em] text-stone-400">
          BRIDGE
        </h2>
        {health && (
          <span className={cn('font-mono text-xs', health.cls)} data-source="sepolia, neutron">
            {health.text}
          </span>
        )}
      </div>

      <div className="mt-4 rounded-[10px] border border-stone-800 bg-stone-950 p-4">
        <div className="flex justify-between text-[13px] text-stone-400">
          <label htmlFor={amountId}>From</label>
          <span>
            Balance {fmt(fromBalance)}
            {fromBalance !== null && decimals !== null && BigInt(fromBalance) > 0n && (
              <>
                {' · '}
                <button
                  type="button"
                  className="text-orange-400 hover:text-orange-300"
                  onClick={() => setAmountText(units(fromBalance, decimals, decimals).replace(/,/g, ''))}
                >
                  Max
                </button>
              </>
            )}
          </span>
        </div>
        <div className="mt-2.5 flex items-center justify-between gap-3">
          <ChainChip chain={from} />
          <input
            id={amountId}
            inputMode="decimal"
            maxLength={AMOUNT_MAX_CHARS}
            autoComplete="off"
            placeholder="0.00"
            value={amountText}
            onChange={(e) => setAmountText(e.target.value)}
            className="w-40 min-w-0 bg-transparent text-right font-display text-[32px] text-stone-100 outline-none placeholder:text-stone-600 focus-visible:ring-2 focus-visible:ring-orange-400"
          />
        </div>
      </div>

      <div className="-my-2 flex justify-center">
        <button
          type="button"
          aria-label="Swap direction"
          disabled={busy}
          onClick={() => {
            onDirection(s2n ? 'neutron-to-sepolia' : 'sepolia-to-neutron');
            setRecipientText(null);
            tx.reset();
            burn.reset();
          }}
          className="relative z-10 size-11 rounded-lg border border-stone-700 bg-stone-900 text-stone-300 hover:border-orange-400 disabled:opacity-50"
        >
          ⇅
        </button>
      </div>

      <div className="rounded-[10px] border border-stone-800 bg-stone-950 p-4">
        <div className="flex justify-between text-[13px] text-stone-400">
          <span>To</span>
          <span>Balance {fmt(toBalance)}</span>
        </div>
        <div className="mt-2.5 flex items-center justify-between gap-3">
          <ChainChip chain={to} />
          <span className="min-w-0 truncate font-display text-[32px] text-stone-100" aria-label="You receive">
            {receive === null ? '0.00' : fmt(receive)}
          </span>
        </div>
        <label htmlFor={recipientId} className="mt-3.5 block font-mono text-[11px] text-stone-400">
          RECIPIENT
        </label>
        <input
          id={recipientId}
          autoComplete="off"
          maxLength={ADDRESS_MAX_CHARS}
          spellCheck={false}
          placeholder={s2n ? `${cfg.neutron.prefix}1…` : '0x…'}
          value={recipientValue}
          onChange={(e) => setRecipientText(e.target.value)}
          aria-invalid={recipient !== null && !recipient.ok}
          className="mt-1.5 w-full rounded-md border border-stone-800 bg-transparent p-2.5 font-mono text-[13px] text-stone-300 outline-none focus-visible:border-orange-400"
        />
        {recipientText === null && recipientDefault && (
          <div className="mt-1 text-xs text-stone-500">Your connected {s2n ? 'Keplr' : 'Sepolia'} account ({short(recipientDefault, 10, 4)})</div>
        )}
      </div>

      <div className="mt-3.5 grid grid-cols-2 gap-2 text-[13px]">
        <Cell label="Executor fee">{fee === null ? '—' : fmt(fee)}</Cell>
        <Cell label="You receive">{receive === null ? '—' : fmt(receive)}</Cell>
        <Cell label="Waits for">{s2n ? 'Sepolia finality' : 'Challenge window'}</Cell>
        {s2n ? (
          <Cell label="Approval" tone={needsApproval || allowance === null ? undefined : 'ok'}>
            {allowance === null || amount === null ? '—' : needsApproval ? 'needed' : '✓ done'}
          </Cell>
        ) : (
          <Cell label="Approval">not needed</Cell>
        )}
      </div>

      <button
        type="button"
        disabled={!action || busy}
        onClick={action ?? undefined}
        className="mt-4 min-h-12 w-full rounded-[10px] bg-orange-500 p-3.5 text-base break-words font-semibold text-stone-900 hover:bg-orange-400 disabled:cursor-not-allowed disabled:bg-stone-800 disabled:text-stone-400"
      >
        {busy ? 'Working…' : label}
      </button>
      <p className="mt-2.5 text-center text-xs text-stone-400">Simulated first: you only sign a transaction that will succeed.</p>

      <div className="mt-3 space-y-3" aria-live="polite">
        {paused && (
          <Notice tone="error" title="The bridge is paused">
            The guardian paused transfers. Transfers already sent still deliver once it is unpaused.
          </Notice>
        )}
        {blocker === 'Over the hourly bridge limit' && dest && (
          <Notice tone="error" title="Over the hourly bridge limit">
            At most {fmt(dest.available)} tUSDC can move this way right now; the limit refills over the hour.
          </Notice>
        )}
        {fromWalletMissing && (s2n ? evm.error : keplr.error) && (
          <Notice tone="warn" title={s2n ? 'Your Sepolia wallet is not connected' : 'Keplr is not connected'}>
            {s2n ? evm.error : keplr.error}
          </Notice>
        )}
        <LiveError live={sepAcct} what="your Sepolia balance" />
        <LiveError live={ntrAcct} what={`your ${cosmos} balance`} />
        <TxStatus state={tx.state} done={lastAction} />
        <BurnStatusNotice state={burn.state} />
      </div>
    </section>
  );
}
