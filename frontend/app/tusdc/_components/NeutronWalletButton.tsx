'use client';

import { short } from '@/lib/client/format';
import { useNeutronWallet } from '@/lib/client/keplr';

/** Connects Keplr for the Neutron side of a transfer. */
export function NeutronWalletButton() {
  const w = useNeutronWallet();
  if (w.address) {
    return (
      <span className="inline-flex items-center gap-2">
        <span className="font-mono text-sm text-emerald-400" title={w.address}>
          ● {short(w.address, 10, 4)}
        </span>
        <button type="button" onClick={w.disconnect} className="min-h-11 px-2 text-sm text-stone-400 hover:text-stone-100">
          Disconnect
        </button>
      </span>
    );
  }
  return (
    <span className="relative inline-flex flex-col items-end">
      <button
        type="button"
        disabled={w.connecting}
        onClick={() => void w.connect()}
        className="min-h-11 rounded-lg border border-stone-700 px-3.5 py-2 text-sm text-stone-100 hover:border-orange-400 disabled:opacity-50"
      >
        {w.connecting ? 'Connecting…' : 'Connect Keplr'}
      </button>
      {w.error && (
        <span role="alert" className="absolute top-full right-0 z-20 mt-2 w-72 rounded-lg border border-red-900 bg-stone-900 p-3 text-sm text-stone-300">
          {w.error}
        </span>
      )}
    </span>
  );
}
