'use client';

import { useEffect, useRef } from 'react';
import { short } from '@/lib/client/format';
import { useWallet } from '@/lib/client/wallet';

/** Connects the visitor's Ethereum wallet; offers a choice when several are installed. */
export function WalletButton() {
  const w = useWallet();
  const { choosing, setChoosing } = w;
  const first = useRef<HTMLButtonElement>(null);
  // Other buttons on the page open this choice too, so bring it into view.
  useEffect(() => {
    if (choosing) first.current?.focus();
  }, [choosing]);
  if (w.account) {
    return (
      <span className="inline-flex items-center gap-2">
        <span className="font-mono text-sm text-emerald-400" title={w.account}>
          ● {short(w.account)}
        </span>
        <button type="button" onClick={w.disconnect} className="min-h-11 px-2 text-sm text-stone-400 hover:text-stone-100">
          Disconnect
        </button>
      </span>
    );
  }
  const several = w.wallets.length > 1;
  return (
    <span className="relative inline-flex flex-col items-end">
      <button
        type="button"
        disabled={w.connecting}
        aria-expanded={several ? choosing : undefined}
        onClick={() => (choosing ? setChoosing(false) : void w.connect())}
        className="min-h-11 rounded-lg border border-stone-700 px-3.5 py-2 text-sm text-stone-100 hover:border-orange-400 disabled:opacity-50"
      >
        {w.connecting ? 'Connecting…' : 'Connect wallet'}
      </button>
      {several && choosing && (
        <ul className="absolute top-full right-0 z-20 mt-2 min-w-52 list-none rounded-lg border border-stone-700 bg-stone-900 p-1.5">
          {w.wallets.map((x, i) => (
            <li key={x.info.uuid}>
              <button
                ref={i === 0 ? first : undefined}
                type="button"
                onClick={() => void w.connect(x)}
                className="flex min-h-11 w-full items-center gap-2 rounded-md px-3 text-left text-sm text-stone-100 hover:bg-stone-800"
              >
                {/* EIP-6963 icons are data: URIs, which the CSP allows for images. */}
                {x.info.icon.startsWith('data:image/') && (
                  // eslint-disable-next-line @next/next/no-img-element -- a data: URI, nothing to optimise
                  <img src={x.info.icon} alt="" width={20} height={20} />
                )}
                {x.info.name}
              </button>
            </li>
          ))}
        </ul>
      )}
      {w.error && (
        <span role="alert" className="absolute top-full right-0 z-20 mt-2 w-72 rounded-lg border border-red-900 bg-stone-900 p-3 text-sm text-stone-300">
          {w.error}
        </span>
      )}
    </span>
  );
}
