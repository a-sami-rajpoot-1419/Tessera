// A Neutron → Sepolia burn through the website's API, signed the way Keplr signs
// (SIGN_MODE_DIRECT over the bytes lib/client/neutron-burn.ts builds): account read,
// simulation, broadcast, then the message ID from the committed transaction. Shared by
// e2e-burn.ts and bench-testnet.ts.

import { DirectSecp256k1HdWallet } from '@cosmjs/proto-signing';
import { authInfo, burnBody, SIMULATION_GAS, txBase64 } from '../lib/client/neutron-burn.ts';

export type Api = <T>(path: string, init?: RequestInit) => Promise<T>;

/** The website's /api/v1 at `web`, called as the client address `ip`. */
export function apiAt(web: string, ip: string): Api {
  return async <T>(path: string, init: RequestInit = {}): Promise<T> => {
    const res = await fetch(`${web}/api/v1/${path}`, {
      ...init,
      headers: { 'x-forwarded-for': ip, ...(init.body ? { 'content-type': 'application/json' } : {}) },
      signal: AbortSignal.timeout(30_000),
    });
    const body = await res.json();
    if (!res.ok) throw new Error(`${path}: HTTP ${res.status}: ${JSON.stringify(body)}`);
    return body as T;
  };
}

type Deployment = { neutron: { chain_id: string; chain: { name: string; bech32_prefix: string }; contracts: { bridge_mint: string } } };

export async function burn(api: Api, mnemonic: string, recipient: `0x${string}`, amount: bigint, fee: bigint) {
  const dep = await api<Deployment>('protocol/deployment');
  const wallet = await DirectSecp256k1HdWallet.fromMnemonic(mnemonic, { prefix: dep.neutron.chain.bech32_prefix });
  const [{ address, pubkey }] = await wallet.getAccounts();
  const overview = await api<{ token: { neutronDenom: string } }>('tusdc/overview');
  const acct = await api<{ account: { number: string; sequence: string } | null; feeDenom: string }>(`tusdc/neutron/accounts/${address}`);
  if (!acct.account) throw new Error(`${address} has no account on ${dep.neutron.chain.name}`);

  const body = burnBody({
    sender: address,
    bridgeMint: dep.neutron.contracts.bridge_mint,
    denom: overview.token.neutronDenom,
    amount,
    fee,
    recipient,
  });
  const sequence = BigInt(acct.account.sequence);
  const unsigned = txBase64(
    body,
    authInfo(pubkey, sequence, { gasLimit: SIMULATION_GAS, amount: { denom: acct.feeDenom, amount: '0' } }),
    new Uint8Array(64),
  );
  const sim = await api<{ gasLimit: string; fee: { denom: string; amount: string } }>('tusdc/neutron/simulate', {
    method: 'POST',
    body: JSON.stringify({ tx: unsigned }),
  });

  const auth = authInfo(pubkey, sequence, { gasLimit: BigInt(sim.gasLimit), amount: sim.fee });
  const { signature } = await wallet.signDirect(address, {
    bodyBytes: body,
    authInfoBytes: auth,
    chainId: dep.neutron.chain_id,
    accountNumber: BigInt(acct.account.number),
  });
  const { hash } = await api<{ hash: string }>('tusdc/neutron/broadcast', {
    method: 'POST',
    body: JSON.stringify({ tx: txBase64(body, auth, Buffer.from(signature.signature, 'base64')) }),
  });

  for (let i = 0; i < 60; i++) {
    const s = await api<{ status: string; messageId?: string; log?: string }>(`tusdc/neutron/txs/${hash}`);
    if (s.status === 'committed') {
      return { hash, messageId: s.messageId as `0x${string}` };
    }
    if (s.status === 'failed') throw new Error(`burn ${hash} failed: ${s.log}`);
    await new Promise((r) => setTimeout(r, 1000));
  }
  throw new Error(`burn ${hash} not committed after 60s`);
}
