'use client';

import { useEffect, useState } from 'react';
import { usePublicConfig } from '@/lib/client/config';
import { useWallet } from '@/lib/client/wallet';

/** The connected account's ETH balance, read through the wallet, on the deployment's chain. */
export function useWalletBalance(refreshKey: unknown): bigint | null {
  const cfg = usePublicConfig();
  const { provider, account, chainId } = useWallet();
  const [bal, setBal] = useState<bigint | null>(null);
  useEffect(() => {
    if (!provider || !account || chainId !== cfg.sepolia.chainId) return;
    let live = true;
    provider
      .request({ method: 'eth_getBalance', params: [account, 'latest'] })
      .then((hex) => live && setBal(BigInt(hex)))
      // A failed read shows no balance (a dash), never a stale or guessed one.
      .catch(() => live && setBal(null));
    return () => {
      live = false;
    };
  }, [provider, account, chainId, cfg.sepolia.chainId, refreshKey]);
  return provider && account && chainId === cfg.sepolia.chainId ? bal : null;
}
