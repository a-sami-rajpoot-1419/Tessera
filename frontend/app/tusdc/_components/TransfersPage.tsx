'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useId, useState } from 'react';
import { isAddress } from 'viem';
import { Hash } from '@/components/ui/Hash';
import { ListBox, PAGE_ROWS } from '@/components/ui/ListBox';
import { LiveError } from '@/components/ui/LiveNote';
import { Notice } from '@/components/ui/Notice';
import { Eyebrow } from '@/components/ui/Section';
import { useNow } from '@/components/ui/use-now';
import { appHref, neutronTxUrl, sepoliaTxUrl, usePublicConfig } from '@/lib/client/config';
import { ago, short, units } from '@/lib/client/format';
import { useNeutronWallet } from '@/lib/client/keplr';
import { useLive } from '@/lib/client/live';
import type { TransfersResponse, TransferSummary, TusdcOverview } from '@/lib/client/types';
import { useWallet } from '@/lib/client/wallet';

const TRANSFER_ID = /^0x[0-9a-fA-F]{64}$/;

const STAGE: Record<string, { label: string; cls: string }> = {
  sent: { label: '◷ IN FLIGHT', cls: 'text-amber-400' },
  provable: { label: '◷ PROVABLE', cls: 'text-amber-400' },
  executed: { label: '✓ EXECUTED', cls: 'text-emerald-400' },
};

/** The most transfers of one account the API lists. */
const MAX_LISTED = 200;

/** One account's newest transfers up to and including `page`, and one more to tell if there is a next. */
function useAccountTransfers(account: string | null, page: number) {
  const limit = Math.min(MAX_LISTED, (page + 1) * PAGE_ROWS + 1);
  return useLive<TransfersResponse>(account ? `/api/v1/tusdc/transfers?account=${encodeURIComponent(account)}&limit=${limit}` : null, 10_000);
}

export function TransfersPage({ watch }: { watch: string | null }) {
  const cfg = usePublicConfig();
  const { name: cosmos, prefix } = cfg.neutron;
  const isCosmosAddress = (a: string) => a.startsWith(`${prefix}1`) && /^[02-9ac-hj-np-z]{38,58}$/.test(a.slice(prefix.length + 1));
  const router = useRouter();
  const now = useNow(5_000);
  const evm = useWallet();
  const keplr = useNeutronWallet();
  const ov = useLive<TusdcOverview>('/api/v1/tusdc/overview', 0);
  const watched = watch && (isAddress(watch, { strict: false }) || isCosmosAddress(watch)) ? watch : null;
  const listKey = watched ?? `${evm.account} ${keplr.address}`;
  // Another account's list starts at its first page.
  const [paging, setPaging] = useState({ listKey, page: 0 });
  const page = paging.listKey === listKey ? paging.page : 0;
  const a = useAccountTransfers(watched ?? evm.account, page);
  const b = useAccountTransfers(watched ? null : keplr.address, page);
  const [lookup, setLookup] = useState('');
  const [lookupError, setLookupError] = useState<string | null>(null);
  const inputId = useId();
  const decimals = ov.data?.token.decimals ?? null;

  const byId = new Map<string, TransferSummary>();
  for (const t of [...(a.data?.transfers ?? []), ...(b.data?.transfers ?? [])]) byId.set(t.id, t);
  // Both accounts' lists are merged here, so a page is cut from the merged list. Past
  // MAX_LISTED one list could miss rows the other has, so paging stops there.
  const all = [...byId.values()].sort((x, y) => Date.parse(y.sent.at) - Date.parse(x.sent.at)).slice(0, MAX_LISTED);
  const rows = all.slice(page * PAGE_ROWS, (page + 1) * PAGE_ROWS);
  const hasMore = all.length > (page + 1) * PAGE_ROWS;
  const accounts = watched ? [watched] : [evm.account, keplr.address].filter((x): x is NonNullable<typeof x> => Boolean(x));
  const loading = a.loading || b.loading;

  const go = () => {
    const v = lookup.trim();
    setLookupError(null);
    if (TRANSFER_ID.test(v)) router.push(appHref(cfg, 'tusdc', `/transfers/${v.toLowerCase()}`));
    else if (isAddress(v, { strict: false }) || isCosmosAddress(v)) router.push(appHref(cfg, 'tusdc', `/transfers?account=${v}`));
    else setLookupError(`Enter a transfer ID (0x + 64 hex digits), a 0x address or a ${prefix}1 address.`);
  };

  return (
    <>
      <Eyebrow>{watched ? 'WATCH-ONLY' : 'MY TRANSFERS'}</Eyebrow>
      <h1 className="mt-2.5 font-display text-4xl text-stone-100 sm:text-[52px]">
        {watched ? `Transfers of ${short(watched, 10, 6)}` : 'Your transfers, both directions.'}
      </h1>
      <p className="mt-2.5 max-w-2xl text-stone-300">
        Read from the index of both chains and Sepolia’s newest blocks. Every transfer has its own watch-only page, which needs no wallet.
      </p>

      <form
        className="mt-6 flex max-w-2xl flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          go();
        }}
      >
        <div className="min-w-0 flex-[1_1_320px]">
          <label htmlFor={inputId} className="font-mono text-[11px] tracking-[0.15em] text-stone-400">
            LOOK UP A TRANSFER OR AN ACCOUNT
          </label>
          <input
            id={inputId}
            value={lookup}
            onChange={(e) => setLookup(e.target.value)}
            spellCheck={false}
            autoComplete="off"
            placeholder={`0x… transfer ID, 0x… or ${prefix}1… address`}
            aria-invalid={lookupError !== null}
            aria-describedby={lookupError ? `${inputId}-err` : undefined}
            className="mt-1.5 min-h-11 w-full rounded-lg border border-stone-700 bg-stone-950 px-3 font-mono text-sm text-stone-200 outline-none focus-visible:border-orange-400"
          />
        </div>
        <button type="submit" className="min-h-11 rounded-lg border border-stone-700 px-4 text-sm text-stone-100 hover:border-orange-400">
          Look up
        </button>
        {lookupError && (
          <p id={`${inputId}-err`} role="alert" className="w-full text-sm text-red-400">
            {lookupError}
          </p>
        )}
      </form>

      <div className="mt-8 space-y-3">
        <LiveError live={a} what="transfers" />
        <LiveError live={b} what={`${cosmos} transfers`} />
      </div>

      {(a.data?.sepoliaLive === false || b.data?.sepoliaLive === false) && (
        <Notice tone="warn" title="Sepolia is not answering" className="mt-3">
          Until it does, steps on Sepolia appear here only once Ethereum has finalized them.
        </Notice>
      )}

      {accounts.length === 0 ? (
        <div className="mt-6 rounded-[10px] border border-dashed border-stone-700 p-6 text-center">
          <div className="font-display text-[26px] text-stone-100">Connect a wallet, or look one up</div>
          <p className="mt-2 text-sm text-stone-400">Connect your Sepolia wallet or Keplr above to list your transfers.</p>
        </div>
      ) : loading && all.length === 0 ? (
        <div aria-busy="true" className="skeleton mt-6 h-40 rounded-[10px]" />
      ) : all.length === 0 ? (
        <div className="mt-6 rounded-[10px] border border-dashed border-stone-700 p-6 text-center">
          <div className="font-display text-[26px] text-stone-100">No transfers yet</div>
          <p className="mt-2 text-sm text-stone-400">
            None indexed for {accounts.map((x) => short(x, 10, 4)).join(' or ')}.{' '}
            <Link href={appHref(cfg, 'tusdc')}>Make the first one →</Link>
          </p>
        </div>
      ) : (
        <div className="mt-6">
          <ListBox
            label="Transfers"
            page={page}
            rows={rows.length}
            hasMore={hasMore}
            onPage={(next) => setPaging({ listKey, page: next })}
            busy={a.turning || b.turning}
            note={all.length === MAX_LISTED && !hasMore && 'older transfers are not listed; look one up by its ID'}
          >
            <table className="data-table min-w-[980px]" data-source="index">
              <thead>
                <tr>
                  <th scope="col" className="w-[18%]">DIRECTION</th>
                  <th scope="col" className="w-[15%]">AMOUNT</th>
                  <th scope="col" className="w-[15%]">STAGE</th>
                  <th scope="col" className="w-[13%]">SENT</th>
                  <th scope="col" className="w-[23%]">TRANSACTIONS</th>
                  <th scope="col" className="w-[16%]">TRANSFER</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((t) => {
                  const s = STAGE[t.stage] ?? { label: t.stage.toUpperCase(), cls: 'text-stone-400' };
                  const fromSepolia = t.direction === 'sepolia-to-neutron';
                  const [srcUrl, dstUrl] = fromSepolia ? [sepoliaTxUrl, neutronTxUrl] : [neutronTxUrl, sepoliaTxUrl];
                  return (
                    <tr key={t.id}>
                      <td>{fromSepolia ? `Sepolia → ${cosmos}` : `${cosmos} → Sepolia`}</td>
                      <td className="font-mono">{decimals === null || t.amount === null ? '—' : units(t.amount, decimals)} tUSDC</td>
                      <td className={`font-mono text-xs ${s.cls}`}>{s.label}</td>
                      <td title={t.sent.at}>{ago(t.sent.at, now)}</td>
                      <td className="text-sm">
                        <div>
                          <span className="text-xs text-stone-500">sent </span>
                          <Hash value={t.sent.tx} href={srcUrl(cfg, t.sent.tx)} />
                        </div>
                        {t.executed && (
                          <div className="mt-1">
                            <span className="text-xs text-stone-500">delivered </span>
                            <Hash value={t.executed.tx} href={dstUrl(cfg, t.executed.tx)} />
                          </div>
                        )}
                      </td>
                      <td>
                        <Link href={appHref(cfg, 'tusdc', `/transfers/${t.id}`)} className="font-mono">
                          {short(t.id)} →
                        </Link>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </ListBox>
        </div>
      )}
    </>
  );
}
