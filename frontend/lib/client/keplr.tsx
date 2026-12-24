'use client';

import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { usePublicConfig, type PublicConfig } from './config';

// The visitor's Neutron wallet (Keplr, or a wallet that injects the same window.keplr API).
// Only what a burn needs: the account's address and public key, and a SIGN_MODE_DIRECT
// signature over bytes this site built. Broadcasting goes through this site's server, which
// accepts only a tUSDC burn (lib/server/neutron-tx.ts).

type KeplrKey = { bech32Address: string; pubKey: Uint8Array; algo: string; isNanoLedger: boolean };
type Currency = { coinDenom: string; coinMinimalDenom: string; coinDecimals: number };
export type KeplrChainInfo = {
  chainId: string;
  chainName: string;
  rpc: string;
  rest: string;
  bip44: { coinType: number };
  bech32Config: Record<string, string>;
  currencies: Currency[];
  feeCurrencies: (Currency & { gasPriceStep: { low: number; average: number; high: number } })[];
  stakeCurrency: Currency;
};

/** The chain as Keplr's experimentalSuggestChain takes it, or null without public endpoints. */
export function keplrChainInfo(c: PublicConfig['neutron']): KeplrChainInfo | null {
  if (!c.rpc || !c.rest) return null;
  const fee = { coinDenom: c.feeSymbol, coinMinimalDenom: c.feeDenom, coinDecimals: c.feeDecimals };
  const p = c.prefix;
  return {
    chainId: c.chainId,
    chainName: c.name,
    rpc: c.rpc,
    rest: c.rest,
    bip44: { coinType: 118 }, // the Cosmos default, and what secp256k1 accounts use
    bech32Config: {
      bech32PrefixAccAddr: p,
      bech32PrefixAccPub: `${p}pub`,
      bech32PrefixValAddr: `${p}valoper`,
      bech32PrefixValPub: `${p}valoperpub`,
      bech32PrefixConsAddr: `${p}valcons`,
      bech32PrefixConsPub: `${p}valconspub`,
    },
    currencies: [fee],
    feeCurrencies: [{ ...fee, gasPriceStep: { low: c.gasPrice, average: c.gasPrice, high: c.gasPrice } }],
    stakeCurrency: fee,
  };
}
type SignDoc = { bodyBytes: Uint8Array; authInfoBytes: Uint8Array; chainId: string; accountNumber: bigint };
type DirectSignResponse = {
  signed: { bodyBytes: Uint8Array; authInfoBytes: Uint8Array };
  signature: { signature: string };
};
export type KeplrApi = {
  enable(chainId: string): Promise<void>;
  /** Asks the visitor to add a chain Keplr does not know; resolves at once for one it does. */
  experimentalSuggestChain?(info: KeplrChainInfo): Promise<void>;
  getKey(chainId: string): Promise<KeplrKey>;
  signDirect(chainId: string, signer: string, doc: SignDoc): Promise<DirectSignResponse>;
};

export type NeutronWallet = {
  available: boolean;
  address: string | null;
  pubKey: Uint8Array | null;
  connecting: boolean;
  error: string | null;
  connect: () => Promise<void>;
  disconnect: () => void;
  /** Signs `doc` with the connected key; returns the bytes as signed (the wallet may change the fee). */
  sign: (doc: Omit<SignDoc, 'chainId'>) => Promise<{ bodyBytes: Uint8Array; authInfoBytes: Uint8Array; signature: Uint8Array }>;
};

const Ctx = createContext<NeutronWallet | null>(null);

const keplr = (): KeplrApi | undefined => (window as { keplr?: KeplrApi }).keplr;

/** The visitor said no in Keplr. Other failures can contain "rejected" too, such as a node's. */
export function isKeplrRejection(err: unknown): boolean {
  const m = err instanceof Error ? err.message : String(err);
  return /^(request rejected|user (rejected|denied|cancell?ed)\b.*|(request|signature) (denied|cancell?ed)( by (the )?user)?)\.?$/i.test(m.trim());
}

/** The account's key, or an error the visitor can act on when a burn could not use it. */
async function readKey(k: KeplrApi, chainId: string): Promise<{ key: KeplrKey } | { error: string }> {
  const key = await k.getKey(chainId);
  return key.algo === 'secp256k1' ? { key } : { error: `This Keplr account uses ${key.algo} keys; a burn needs a secp256k1 account.` };
}

function keplrMessage(err: unknown, chainId: string): string {
  const m = err instanceof Error ? err.message : String(err);
  if (isKeplrRejection(err)) return 'You declined in Keplr. Nothing was signed.';
  if (/no (modular )?chain info|not supported|unknown chain/i.test(m)) {
    return `Keplr does not know the chain ${chainId}. Add it to Keplr, then connect again.`;
  }
  return `Keplr did not answer: ${m}`;
}

export function NeutronWalletProvider({ children }: { children: React.ReactNode }) {
  const chain = usePublicConfig().neutron;
  const { chainId } = chain;
  const [available, setAvailable] = useState(false);
  const [key, setKey] = useState<KeplrKey | null>(null);
  const [connecting, setConnecting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    // Keplr injects window.keplr once its content script has run, which can be after load.
    const check = () => setAvailable(Boolean(keplr()));
    check();
    window.addEventListener('load', check);
    const t = window.setTimeout(check, 500);
    return () => {
      window.removeEventListener('load', check);
      window.clearTimeout(t);
    };
  }, []);

  useEffect(() => {
    if (!key) return;
    // Keplr announces an account switch; read the key again for the new account.
    const onChange = () => {
      const k = keplr();
      if (!k) return;
      readKey(k, chainId).then(
        (r) => {
          setKey('key' in r ? r.key : null);
          setError('key' in r ? null : r.error);
        },
        (err: unknown) => {
          setKey(null);
          setError(keplrMessage(err, chainId));
        },
      );
    };
    window.addEventListener('keplr_keystorechange', onChange);
    return () => window.removeEventListener('keplr_keystorechange', onChange);
  }, [key, chainId]);

  const connect = useCallback(async () => {
    const k = keplr();
    setError(null);
    if (!k) {
      setError('Keplr was not found. Install the Keplr extension and reload this page.');
      return;
    }
    setConnecting(true);
    try {
      const info = keplrChainInfo(chain);
      if (info && k.experimentalSuggestChain) await k.experimentalSuggestChain(info);
      await k.enable(chainId);
      const r = await readKey(k, chainId);
      if ('key' in r) setKey(r.key);
      else setError(r.error);
    } catch (err) {
      setError(keplrMessage(err, chainId));
    } finally {
      setConnecting(false);
    }
  }, [chain, chainId]);

  const disconnect = useCallback(() => setKey(null), []);

  const sign = useCallback<NeutronWallet['sign']>(
    async (doc) => {
      const k = keplr();
      if (!k || !key) throw new Error('Connect Keplr first.');
      const r = await k.signDirect(chainId, key.bech32Address, { ...doc, chainId });
      const signature = Uint8Array.from(atob(r.signature.signature), (c) => c.charCodeAt(0));
      return { bodyBytes: r.signed.bodyBytes, authInfoBytes: r.signed.authInfoBytes, signature };
    },
    [chainId, key],
  );

  const value = useMemo<NeutronWallet>(
    () => ({
      available,
      address: key?.bech32Address ?? null,
      pubKey: key?.pubKey ?? null,
      connecting,
      error,
      connect,
      disconnect,
      sign,
    }),
    [available, key, connecting, error, connect, disconnect, sign],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useNeutronWallet(): NeutronWallet {
  const v = useContext(Ctx);
  if (!v) throw new Error('useNeutronWallet outside NeutronWalletProvider');
  return v;
}
