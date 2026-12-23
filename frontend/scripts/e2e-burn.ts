// A Neutron → Sepolia burn through the website's API, signed the way Keplr signs
// (SIGN_MODE_DIRECT over the bytes lib/client/neutron-burn.ts builds): account read,
// simulation, broadcast, then the message ID from the committed transaction. Used by
// scripts/devnet/e2e.sh. Prints the message ID.
//
// Usage: E2E_MNEMONIC=... node scripts/e2e-burn.ts <web-url> <client-ip> <recipient 0x…> <amount> <fee>

import { DirectSecp256k1HdWallet } from '@cosmjs/proto-signing';
import { authInfo, burnBody, SIMULATION_GAS, txBase64 } from '../lib/client/neutron-burn.ts';

const [web, clientIp, recipient, amountArg, feeArg] = process.argv.slice(2);
const mnemonic = process.env.E2E_MNEMONIC;
if (!web || !clientIp || !recipient?.startsWith('0x') || !amountArg || !feeArg || !mnemonic) {
  console.error('usage: E2E_MNEMONIC=... node scripts/e2e-burn.ts <web-url> <client-ip> <recipient> <amount> <fee>');
  process.exit(2);
}

async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const res = await fetch(`${web}/api/v1/${path}`, {
    ...init,
    headers: { 'x-forwarded-for': clientIp, ...(init.body ? { 'content-type': 'application/json' } : {}) },
  });
  const body = await res.json();
  if (!res.ok) throw new Error(`${path}: HTTP ${res.status}: ${JSON.stringify(body)}`);
  return body as T;
}

const dep = await api<{ neutron: { chain_id: string; chain: { name: string; bech32_prefix: string }; contracts: { bridge_mint: string } } }>('protocol/deployment');
const wallet = await DirectSecp256k1HdWallet.fromMnemonic(mnemonic, { prefix: dep.neutron.chain.bech32_prefix });
const [{ address, pubkey }] = await wallet.getAccounts();
const overview = await api<{ token: { neutronDenom: string } }>('tusdc/overview');
const acct = await api<{ account: { number: string; sequence: string } | null; feeDenom: string }>(`tusdc/neutron/accounts/${address}`);
if (!acct.account) throw new Error(`${address} has no account on ${dep.neutron.chain.name}`);

const body = burnBody({
  sender: address,
  bridgeMint: dep.neutron.contracts.bridge_mint,
  denom: overview.token.neutronDenom,
  amount: BigInt(amountArg),
  fee: BigInt(feeArg),
  recipient: recipient as `0x${string}`,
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
    console.log(s.messageId);
    process.exit(0);
  }
  if (s.status === 'failed') throw new Error(`burn ${hash} failed: ${s.log}`);
  await new Promise((r) => setTimeout(r, 1000));
}
throw new Error(`burn ${hash} not committed after 60s`);
