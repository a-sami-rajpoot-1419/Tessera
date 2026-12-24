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
  type PublicClient,
  type ReplacementReason,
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
  /** Connects `w`, or the only wallet there is. With several, it opens the choice instead. */
  connect: (w?: Announced) => Promise<void>;
  /** The visitor is being asked which of several wallets to use. */
  choosing: boolean;
  setChoosing: (open: boolean) => void;
  disconnect: () => void;
  provider: EIP1193Provider | null;
};

const Ctx = createContext<WalletState | null>(null);

function providerCode(err: unknown): number | undefined {
  const c = (err as { code?: unknown })?.code;
  return typeof c === 'number' ? c : undefined;
}

/** What to tell a visitor whose wallet did not connect. */
export function describeConnectError(err: unknown): string {
  switch (providerCode(err)) {
    case 4001:
      return 'You declined the connection in your wallet.';
    case -32002:
      return 'Your wallet already has a request waiting. Open it and answer that one.';
    default:
      return 'The wallet did not connect. Unlock it and try again.';
  }
}

// The wallet to reconnect after a reload, by its EIP-6963 name. The wallet still decides:
// it is asked for accounts it already shares, which opens no prompt.
const LAST_WALLET = 'tessera.wallet';
const remember = (rdns: string | null) => {
  try {
    if (rdns === null) localStorage.removeItem(LAST_WALLET);
    else localStorage.setItem(LAST_WALLET, rdns);
  } catch {
    // Storage is blocked: the visitor connects by hand after each reload.
  }
};
const remembered = () => {
  try {
    return localStorage.getItem(LAST_WALLET);
  } catch {
    return null;
  }
};

export function WalletProvider({ children }: { children: React.ReactNode }) {
  const [wallets, setWallets] = useState<Announced[]>([]);
  const [active, setActive] = useState<Announced | null>(null);
  const [account, setAccount] = useState<Address | null>(null);
  const [chainId, setChainId] = useState<number | null>(null);
  const [connecting, setConnecting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [choosing, setChoosing] = useState(false);
  const restored = useRef(false);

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
    // Some injected providers have no events. The page then keeps what it read at connection.
    p.on?.('accountsChanged', onAccounts);
    p.on?.('chainChanged', onChain);
    return () => {
      p.removeListener?.('accountsChanged', onAccounts);
      p.removeListener?.('chainChanged', onChain);
    };
  }, [active]);

  const adopt = useCallback(async (w: Announced, accounts: readonly string[]) => {
    const chain = await w.provider.request({ method: 'eth_chainId' });
    setActive(w);
    setAccount(getAddress(accounts[0]));
    setChainId(Number(chain));
  }, []);

  useEffect(() => {
    if (active || restored.current) return;
    const last = remembered();
    const w = last === null ? undefined : wallets.find((x) => x.info.rdns === last);
    if (!w) return;
    restored.current = true;
    w.provider.request({ method: 'eth_accounts' }).then(
      (accounts) => (accounts.length > 0 ? adopt(w, accounts) : undefined),
    ).catch(() => {
      // Nothing was asked of the visitor, so there is nothing to report: they can connect by hand.
    });
  }, [wallets, active, adopt]);

  const connect = useCallback(
    async (w?: Announced) => {
      const target = w ?? wallets[0];
      setError(null);
      restored.current = true;
      if (!w && wallets.length > 1) {
        setChoosing(true);
        return;
      }
      setChoosing(false);
      if (!target) {
        setError('No browser wallet found. Install one, such as MetaMask or Rabby, and reload.');
        return;
      }
      setConnecting(true);
      try {
        const accounts = await target.provider.request({ method: 'eth_requestAccounts' });
        if (accounts.length === 0) {
          setError('Your wallet shared no account. Allow one for this site and try again.');
          return;
        }
        await adopt(target, accounts);
        remember(target.info.rdns);
      } catch (err) {
        setError(describeConnectError(err));
      } finally {
        setConnecting(false);
      }
    },
    [wallets, adopt],
  );

  const disconnect = useCallback(() => {
    setActive(null);
    setAccount(null);
    setChainId(null);
    remember(null);
  }, []);

  const value = useMemo<WalletState>(
    () => ({ wallets, account, chainId, connecting, error, connect, choosing, setChoosing, disconnect, provider: active?.provider ?? null }),
    [wallets, account, chainId, connecting, error, connect, choosing, disconnect, active],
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

/**
 * Waits for a sent transaction. A wallet can replace it from its own window: with a higher fee,
 * which is the same call under a new hash, or with something else, which includes cancelling.
 */
export async function awaitTransaction(
  pub: Pick<PublicClient, 'waitForTransactionReceipt'>,
  hash: Hash,
  timeout = RECEIPT_TIMEOUT_MS,
): Promise<{ receipt: TransactionReceipt; replaced: ReplacementReason | null }> {
  let replaced: ReplacementReason | null = null;
  const receipt = await pub.waitForTransactionReceipt({ hash, timeout, onReplaced: (r) => (replaced = r.reason) });
  return { receipt, replaced };
}

/** What a mined transaction means for the call the visitor signed. */
export function outcomeOf(receipt: Pick<TransactionReceipt, 'status' | 'transactionHash'>, replaced: ReplacementReason | null): TxState {
  const hash = receipt.transactionHash;
  if (replaced === 'cancelled') {
    return { step: 'failed', title: 'You cancelled the transaction', detail: 'Only the cancellation reached the chain.', hash };
  }
  if (replaced === 'replaced') {
    return { step: 'failed', title: 'Your wallet sent another transaction instead', detail: 'This one did not run.', hash };
  }
  if (receipt.status !== 'success') {
    return { step: 'failed', title: 'The transaction reverted on-chain', detail: 'Its gas was spent; the state did not change.', hash };
  }
  return { step: 'confirmed', hash };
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
        const { receipt, replaced } = await awaitTransaction(pub, hash);
        const outcome = outcomeOf(receipt, replaced);
        setState(outcome);
        return outcome.step === 'confirmed' ? receipt : null;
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
