'use client';

import { Button } from '@/components/ui/Button';
import { LiveError } from '@/components/ui/LiveNote';
import { Eyebrow } from '@/components/ui/Section';
import { TxStatus } from '@/components/ui/TxStatus';
import { useNow } from '@/components/ui/use-now';
import { TUSDCAbi } from '@/lib/abi/TUSDC';
import { usePublicConfig } from '@/lib/client/config';
import { countdown, dateTime, duration, units } from '@/lib/client/format';
import { useLive } from '@/lib/client/live';
import type { SepoliaAccount, TusdcOverview } from '@/lib/client/types';
import { useSepoliaWrite, useWallet } from '@/lib/client/wallet';

// Free test ETH for Sepolia gas. The Cosmos chain's fee token comes from the network's own faucet,
// named in its docs; on a local devnet both are funded at genesis.
const SEPOLIA_ETH_FAUCETS = [
  { name: 'Google Cloud Web3 faucet', href: 'https://cloud.google.com/application/web3/faucet/ethereum/sepolia' },
  { name: 'pk910 proof-of-work faucet', href: 'https://sepolia-faucet.pk910.de/' },
] as const;

export function FaucetPage() {
  const cfg = usePublicConfig();
  const now = useNow();
  const evm = useWallet();
  const tx = useSepoliaWrite();
  const ov = useLive<TusdcOverview>('/api/v1/tusdc/overview', 0);
  const acct = useLive<SepoliaAccount>(evm.account ? `/api/v1/tusdc/sepolia/accounts/${evm.account}` : null, 15_000);
  const a = acct.data;
  const decimals = ov.data?.token.decimals ?? null;
  const fmt = (v: string) => (decimals === null ? '—' : units(v, decimals));
  const wait = a?.faucet.nextClaimAt ? countdown(a.faucet.nextClaimAt, now) : null;
  const busy = ['switching', 'simulating', 'signing', 'pending'].includes(tx.state.step);

  const claim = async () => {
    if (await tx.send({ address: cfg.sepolia.contracts.tusdc, abi: TUSDCAbi, functionName: 'claim' })) acct.retry();
  };

  return (
    <>
      <Eyebrow>FAUCET</Eyebrow>
      <h1 className="mt-2.5 font-display text-4xl text-stone-100 sm:text-[52px]">Test tUSDC, free.</h1>
      <p className="mt-2.5 max-w-2xl text-stone-300">
        tUSDC is a test token on Sepolia with no value. Claim it here, then bridge it to {cfg.neutron.name} and back. {cfg.env === 'devnet'
          ? 'This is a local devnet: accounts are funded with gas at genesis.'
          : `You also need a little Sepolia ETH for gas, and testnet ${cfg.neutron.feeSymbol} for burns on ${cfg.neutron.name}.`}
      </p>

      <div className="mt-8 flex flex-wrap items-start gap-6">
        <section className="flex-[1_1_420px] rounded-xl border border-stone-800 bg-stone-900 p-6" aria-labelledby="claim">
          <h2 id="claim" className="m-0 font-mono text-[11px] font-normal tracking-[0.15em] text-stone-400">
            CLAIM tUSDC ON SEPOLIA
          </h2>
          {!evm.account ? (
            <>
              <p className="mt-3 text-sm text-stone-300">Connect a Sepolia wallet to claim.</p>
              <Button className="mt-4" onClick={() => void evm.connect()}>
                Connect wallet
              </Button>
            </>
          ) : !a ? (
            acct.error ? (
              <div className="mt-4">
                <LiveError live={acct} what="your balance" />
              </div>
            ) : (
              <div aria-busy="true" className="skeleton mt-4 h-24 rounded-lg" />
            )
          ) : (
            <>
              <dl className="mt-4 grid grid-cols-2 gap-3 text-sm" data-source={a.source}>
                <div>
                  <dt className="text-stone-400">Your balance</dt>
                  <dd className="mt-1 font-mono text-lg text-stone-100">{fmt(a.balance)} tUSDC</dd>
                </div>
                <div>
                  <dt className="text-stone-400">Per claim</dt>
                  <dd className="mt-1 font-mono text-lg text-stone-100">
                    {fmt(a.faucet.amount)} <span className="text-xs text-stone-400">every {duration(a.faucet.cooldownSeconds)}</span>
                  </dd>
                </div>
              </dl>
              <Button className="mt-5 w-full" disabled={busy || wait !== null} onClick={() => void claim()}>
                {wait ? `Next claim in ${wait}` : `Claim ${fmt(a.faucet.amount)} tUSDC`}
              </Button>
              {wait && a.faucet.nextClaimAt && (
                <p className="mt-2 text-center text-xs text-stone-400">Available from {dateTime(a.faucet.nextClaimAt)}</p>
              )}
              <div className="mt-3" aria-live="polite">
                <TxStatus state={tx.state} done="Claimed" />
              </div>
            </>
          )}
        </section>

        {cfg.env !== 'devnet' && (
          <section className="flex-[1_1_320px] rounded-xl border border-stone-800 bg-stone-900 p-6" aria-labelledby="gas">
            <h2 id="gas" className="m-0 font-mono text-[11px] font-normal tracking-[0.15em] text-stone-400">
              GAS FOR SEPOLIA
            </h2>
            <ul className="mt-3 list-none space-y-2 p-0 text-sm">
              {SEPOLIA_ETH_FAUCETS.map((f) => (
                <li key={f.href}>
                  <a href={f.href} target="_blank" rel="noreferrer noopener">
                    {f.name} ↗
                  </a>
                </li>
              ))}
            </ul>
            <p className="mt-3 text-sm text-stone-400">For {cfg.neutron.feeSymbol}, use the testnet faucet listed in the {cfg.neutron.name} documentation.</p>
          </section>
        )}
      </div>
    </>
  );
}
