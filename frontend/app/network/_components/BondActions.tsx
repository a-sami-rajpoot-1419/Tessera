'use client';

import { useId, useState } from 'react';
import { Button } from '@/components/ui/Button';
import { usePublicConfig } from '@/lib/client/config';
import { eth } from '@/lib/client/format';
import { BondManagerAbi } from '@/lib/abi/BondManager';
import { AMOUNT_MAX_CHARS } from '@/lib/client/tusdc';
import { useSepoliaWrite } from '@/lib/client/wallet';
import { parseEthInput } from './amount';
import { TxStatus } from '@/components/ui/TxStatus';

type Bond = { availableWei: string; withdrawingWei: string; withdrawableAt: string | null };

/** Bond management for the connected wallet's own relayer account. */
export function BondActions({ bond, now, onDone }: { bond: Bond; now: number; onDone: () => void }) {
  const cfg = usePublicConfig();
  const tx = useSepoliaWrite();
  const [mode, setMode] = useState<'deposit' | 'withdraw' | null>(null);
  const [amount, setAmount] = useState('');
  const [inputError, setInputError] = useState<string | null>(null);
  const [doneText, setDoneText] = useState('Confirmed');
  const inputId = useId();
  const bm = { address: cfg.sepolia.contracts.bondManager, abi: BondManagerAbi } as const;
  const busy = ['switching', 'simulating', 'signing', 'pending'].includes(tx.state.step);
  const withdrawing = BigInt(bond.withdrawingWei) > BigInt(0);
  const ready = bond.withdrawableAt !== null && Date.parse(bond.withdrawableAt) <= now;

  const run = async (label: string, call: () => Promise<unknown>) => {
    setDoneText(label);
    if (await call()) {
      setMode(null);
      setAmount('');
      onDone();
    }
  };

  const submitAmount = async () => {
    const p = parseEthInput(amount);
    if ('error' in p) {
      setInputError(p.error);
      return;
    }
    setInputError(null);
    if (mode === 'deposit') {
      await run(`Deposited ${eth(p.wei)}`, () => tx.send({ ...bm, functionName: 'deposit', value: p.wei }));
    } else {
      if (p.wei > BigInt(bond.availableWei)) {
        setInputError(`At most ${eth(bond.availableWei)} is unlocked.`);
        return;
      }
      await run(`Withdrawal of ${eth(p.wei)} requested`, () =>
        tx.send({ ...bm, functionName: 'requestWithdrawal', args: [p.wei] }),
      );
    }
  };

  return (
    <div className="mt-5 space-y-3">
      <div className="flex flex-wrap gap-2.5">
        <Button disabled={busy} onClick={() => setMode(mode === 'deposit' ? null : 'deposit')} aria-expanded={mode === 'deposit'}>
          Deposit
        </Button>
        <Button
          variant="secondary"
          disabled={busy}
          onClick={() => setMode(mode === 'withdraw' ? null : 'withdraw')}
          aria-expanded={mode === 'withdraw'}
        >
          Request withdrawal
        </Button>
        {withdrawing && (
          <Button
            variant="secondary"
            disabled={busy}
            onClick={() => run('Withdrawal cancelled', () => tx.send({ ...bm, functionName: 'cancelWithdrawal' }))}
          >
            Cancel withdrawal
          </Button>
        )}
        {withdrawing && ready && (
          <Button disabled={busy} onClick={() => run('Withdrawn to your wallet', () => tx.send({ ...bm, functionName: 'withdraw' }))}>
            Withdraw {eth(bond.withdrawingWei)}
          </Button>
        )}
      </div>
      {mode && (
        <form
          className="flex flex-wrap items-end gap-2.5"
          onSubmit={(e) => {
            e.preventDefault();
            void submitAmount();
          }}
        >
          <div className="flex flex-col gap-1.5">
            <label htmlFor={inputId} className="font-mono text-[11px] tracking-[0.15em] text-stone-400">
              {mode === 'deposit' ? 'DEPOSIT (ETH)' : 'WITHDRAW (ETH)'}
            </label>
            <input
              id={inputId}
              inputMode="decimal"
              maxLength={AMOUNT_MAX_CHARS}
              autoComplete="off"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              aria-invalid={inputError ? true : undefined}
              aria-describedby={inputError ? `${inputId}-err` : undefined}
              className="min-h-11 w-48 rounded-lg border border-stone-700 bg-stone-950 px-3 font-mono text-stone-100"
            />
          </div>
          <Button type="submit" disabled={busy}>
            {mode === 'deposit' ? 'Deposit' : 'Request'}
          </Button>
          {inputError && (
            <p id={`${inputId}-err`} role="alert" className="w-full text-sm text-red-400">
              {inputError}
            </p>
          )}
        </form>
      )}
      <TxStatus state={tx.state} done={doneText} />
    </div>
  );
}
