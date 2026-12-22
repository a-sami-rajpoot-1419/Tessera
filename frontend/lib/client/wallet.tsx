'use client';

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import {
  BaseError,
  ContractFunctionRevertedError,
  UserRejectedRequestError,
  createPublicClient,
  createWalletClient,
  custom,
  defineChain,
  getAddress,
  type Abi,
  type Address,
  type Chain,
  type ContractFunctionArgs,
  type ContractFunctionName,
  type EIP1193Provider,
  type Hash,
  type TransactionReceipt,
} from 'viem';
import { revertMessage } from '@/lib/server/errors';
import { usePublicConfig } from './config';

// The visitor's own Ethereum wallet, found through EIP-6963 (with window.ethereum as the
// fallback). Transactions are simulated through the wallet's provider before the wallet is
// asked to sign, so a revert is explained without costing gas, and they are never retried:
// after a failure the visitor decides. No RPC endpoint of ours reaches the browser.

type Announced = { info: { uuid: string; name: string; icon: string; rdns: string }; provider: EIP1193Provider };

export type WalletState = {
  wallets: Announced[];
  account: Address | null;
  chainId: number | null;
  connecting: boolean;
  error: string | null;
  connect: (w?: Announced) => Promise<void>;
  disconnect: () => void;
  provider: EIP1193Provider | null;
};

const Ctx = createContext<WalletState | null>(null);

function providerCode(err: unknown): number | undefined {
  const c = (err as { code?: unknown })?.code;
  return typeof c === 'number' ? c : undefined;
}

export function WalletProvider({ children }: { children: React.ReactNode }) {
  const [wallets, setWallets] = useState<Announced[]>([]);
  const [active, setActive] = useState<Announced | null>(null);
  const [account, setAccount] = useState<Address | null>(null);
  const [chainId, setChainId] = useState<number | null>(null);
  const [connecting, setConnecting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const seen = new Map<string, Announced>();
    const onAnnounce = (e: Event) => {
      const d = (e as CustomEvent<Announced>).detail;
      if (!d?.info?.uuid || !d.provider || seen.has(d.info.uuid)) return;
      seen.set(d.info.uuid, d);
      setWallets([...seen.values()]);
    };
    window.addEventListener('eip6963:announceProvider', onAnnounce);
    window.dispatchEvent(new Event('eip6963:requestProvider'));
    // Wallets that predate EIP-6963 only inject window.ethereum.
    const legacy = (window as { ethereum?: EIP1193Provider }).ethereum;
    const t = window.setTimeout(() => {
      if (seen.size === 0 && legacy) {
        setWallets([{ info: { uuid: 'injected', name: 'Browser wallet', icon: '', rdns: 'injected' }, provider: legacy }]);
      }
    }, 300);
    return () => {
      window.removeEventListener('eip6963:announceProvider', onAnnounce);
      window.clearTimeout(t);
    };
  }, []);

  useEffect(() => {
    if (!active) return;
    const p = active.provider;
    const onAccounts = (a: string[]) => setAccount(a[0] ? getAddress(a[0]) : null);
    const onChain = (c: string) => setChainId(Number(c));
    p.on('accountsChanged', onAccounts);
    p.on('chainChanged', onChain);
    return () => {
      p.removeListener('accountsChanged', onAccounts);
      p.removeListener('chainChanged', onChain);
    };
  }, [active]);

  const connect = useCallback(
    async (w?: Announced) => {
      const target = w ?? wallets[0];
      setError(null);
      if (!target) {
        setError('No browser wallet found. Install one, such as MetaMask or Rabby, and reload.');
        return;
      }
      setConnecting(true);
      try {
        const accounts = await target.provider.request({ method: 'eth_requestAccounts' });
        const chain = await target.provider.request({ method: 'eth_chainId' });
        setActive(target);
        setAccount(accounts[0] ? getAddress(accounts[0]) : null);
        setChainId(Number(chain));
      } catch (err) {
        setError(
          providerCode(err) === 4001
            ? 'You declined the connection in your wallet.'
            : 'The wallet did not connect. Unlock it and try again.',
        );
      } finally {
        setConnecting(false);
      }
    },
    [wallets],
  );

  const disconnect = useCallback(() => {
    setActive(null);
    setAccount(null);
    setChainId(null);
  }, []);

  const value = useMemo<WalletState>(
    () => ({ wallets, account, chainId, connecting, error, connect, disconnect, provider: active?.provider ?? null }),
    [wallets, account, chainId, connecting, error, connect, disconnect, active],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useWallet(): WalletState {
  const v = useContext(Ctx);
  if (!v) throw new Error('useWallet outside WalletProvider');
  return v;
}

export type TxState =
  | { step: 'idle' }
  | { step: 'switching' }
  | { step: 'simulating' }
  | { step: 'signing' }
  | { step: 'pending'; hash: Hash }
  | { step: 'confirmed'; hash: Hash }
  | { step: 'failed'; title: string; detail: string; errorName?: string; hash?: Hash };

/** How long to wait for a sent transaction's receipt before handing over to the explorer. */
export const RECEIPT_TIMEOUT_MS = 180_000;

export function describeTxError(err: unknown): Extract<TxState, { step: 'failed' }> {
  if (providerCode(err) === 4001 || (err instanceof BaseError && err.walk((e) => e instanceof UserRejectedRequestError))) {
    return { step: 'failed', title: 'You cancelled in your wallet', detail: 'Nothing was sent.' };
  }
  if (err instanceof BaseError) {
    const reverted = err.walk((e) => e instanceof ContractFunctionRevertedError);
    if (reverted instanceof ContractFunctionRevertedError) {
      const name = reverted.data?.errorName;
      return { step: 'failed', title: revertMessage(name), detail: 'Checked before signing: nothing was sent.', errorName: name };
    }
    return { step: 'failed', title: 'The wallet could not send the transaction', detail: err.shortMessage };
  }
  return {
    step: 'failed',
    title: 'The wallet could not send the transaction',
    detail: err instanceof Error ? err.message : 'Unknown error.',
  };
}

function sepoliaChain(id: number): Chain {
  return defineChain({
    id,
    name: id === 11155111 ? 'Sepolia' : `Chain ${id}`,
    nativeCurrency: { name: 'Ether', symbol: 'ETH', decimals: 18 },
    rpcUrls: { default: { http: [] } },
  });
}

type WriteArgs<A extends Abi, F extends ContractFunctionName<A, 'payable' | 'nonpayable'>> = {
  address: Address;
  abi: A;
  functionName: F;
  args?: ContractFunctionArgs<A, 'payable' | 'nonpayable', F>;
  value?: bigint;
};

/**
 * One contract call from the connected wallet on the deployment's Sepolia chain. Resolves to
 * the successful receipt (its logs carry what the call emitted), or null after any failure.
 */
export function useSepoliaWrite() {
  const cfg = usePublicConfig();
  const { provider, account, chainId } = useWallet();
  const [state, setState] = useState<TxState>({ step: 'idle' });
  const busy = useRef(false);

  const send = useCallback(
    async <A extends Abi, F extends ContractFunctionName<A, 'payable' | 'nonpayable'>>(
      w: WriteArgs<A, F>,
    ): Promise<TransactionReceipt | null> => {
      if (busy.current) return null;
      if (!provider || !account) {
        setState({ step: 'failed', title: 'Connect a wallet first', detail: 'Nothing was sent.' });
        return null;
      }
      busy.current = true;
      let sent: Hash | undefined;
      const chain = sepoliaChain(cfg.sepolia.chainId);
      try {
        if (chainId !== cfg.sepolia.chainId) {
          setState({ step: 'switching' });
          try {
            await provider.request({
              method: 'wallet_switchEthereumChain',
              params: [{ chainId: `0x${cfg.sepolia.chainId.toString(16)}` }],
            });
          } catch (err) {
            const code = providerCode(err);
            setState({
              step: 'failed',
              title: 'Wallet is on the wrong network',
              detail:
                code === 4902
                  ? `Add the network with chain ID ${cfg.sepolia.chainId} to your wallet, then try again.`
                  : code === 4001
                    ? `You declined switching to chain ${cfg.sepolia.chainId}. Nothing was sent.`
                    : `This deployment runs on chain ${cfg.sepolia.chainId}. Switch to it in your wallet.`,
            });
            return null;
          }
        }
        const transport = custom(provider);
        const pub = createPublicClient({ chain, transport });
        const wallet = createWalletClient({ chain, transport, account });
        setState({ step: 'simulating' });
        // The call's types were checked against its ABI at the call site (WriteArgs); here it
        // is passed on as a plain ABI call.
        const { request } = await pub.simulateContract({
          address: w.address,
          abi: w.abi as Abi,
          functionName: w.functionName as string,
          args: w.args as readonly unknown[] | undefined,
          value: w.value,
          account,
        });
        setState({ step: 'signing' });
        const hash = await wallet.writeContract(request);
        sent = hash;
        setState({ step: 'pending', hash });
        const receipt = await pub.waitForTransactionReceipt({ hash, timeout: RECEIPT_TIMEOUT_MS });
        if (receipt.status !== 'success') {
          setState({ step: 'failed', title: 'The transaction reverted on-chain', detail: 'Its gas was spent; the state did not change.', hash });
          return null;
        }
        setState({ step: 'confirmed', hash });
        return receipt;
      } catch (err) {
        setState(
          sent
            ? {
                step: 'failed',
                title: 'Sent, but not confirmed yet',
                detail: 'Check the transaction before trying again, so it is not sent twice.',
                hash: sent,
              }
            : describeTxError(err),
        );
        return null;
      } finally {
        busy.current = false;
      }
    },
    [provider, account, chainId, cfg.sepolia.chainId],
  );

  return { state, send, reset: () => setState({ step: 'idle' }) };
}
