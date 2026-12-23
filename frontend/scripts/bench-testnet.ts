// The testnet latency campaign: N transfers per direction on the live deployment, delivered
// by the relayers that are already running. Both directions run at once, as in real use:
//   neutron-to-sepolia  one at a time, the next sent once the last one is executed, so no
//                       header proves two of them;
//   sepolia-to-neutron  one lock every LOCK_EVERY_MS, not a multiple of the 384 s epoch, so
//                       the locks fall at different points of Ethereum's finality cycle.
//                       Neighbours can share one finality update, so they are not independent.
// Every transfer goes back to the sender's own accounts. When all are executed and Sepolia
// has finalized them, the website's record and the receipts' gas are written, one JSON line
// per transfer, to <out>/testnet-latency-{n2s,s2n}.jsonl.
//
// Usage: node scripts/bench-testnet.ts <web-url> <transfers> <out-dir>
// with SEPOLIA_RPC_URL, SEPOLIA_DEPLOYER_PRIVATE_KEY and NEUTRON_DEPLOYER_MNEMONIC set
// (scripts/bench/latency-testnet.sh does it).

import { appendFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { DirectSecp256k1HdWallet } from '@cosmjs/proto-signing';
import { fromBech32 } from '@cosmjs/encoding';
import { createPublicClient, createWalletClient, http, pad, parseEventLogs, toHex, type Hex } from 'viem';
import { privateKeyToAccount } from 'viem/accounts';
import { sepolia } from 'viem/chains';
import { BridgeVaultAbi } from '../lib/abi/BridgeVault.ts';
import { TesseraInboxAbi } from '../lib/abi/TesseraInbox.ts';
import { TesseraOutboxAbi } from '../lib/abi/TesseraOutbox.ts';
import { TUSDCAbi } from '../lib/abi/TUSDC.ts';
import { apiAt, burn } from './burn.ts';

const AMOUNT = 10n ** 18n; // 1 tUSDC
const FEE = AMOUNT / 100n; // the 1% cap
const LOCK_EVERY_MS = 137_000;
const DELIVERY_WAIT_MS = 45 * 60_000;
const SETTLE_WAIT_MS = 60 * 60_000;

const [web, countArg, out] = process.argv.slice(2);
const { SEPOLIA_RPC_URL: rpc, SEPOLIA_DEPLOYER_PRIVATE_KEY: key, NEUTRON_DEPLOYER_MNEMONIC: mnemonic } = process.env;
const n = Number(countArg);
if (!web || !Number.isInteger(n) || n < 1 || !out || !rpc || !key || !mnemonic) {
  console.error('usage: node scripts/bench-testnet.ts <web-url> <transfers> <out-dir> (keys and RPC from the environment)');
  process.exit(2);
}

type Manifest = {
  sepolia: { chain_id: number; contracts: Record<'tusdc' | 'bridge_vault' | 'inbox' | 'outbox', Hex> };
  neutron: { chain: { bech32_prefix: string; rpc: string } };
};
type Side = { tx: Hex; at: string; final: boolean } | null;
type Transfer = {
  stage: string;
  sent: Side;
  executed: Side;
  proof: { submitted?: { tx: Hex }; finalized?: { tx: Hex } | null; proven?: { tx: Hex } } | null;
};
type Row = { i: number; id: Hex; tx: Hex; wall: { broadcast: number; executed?: number } };

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
/** Public endpoints drop a request now and then: a few tries, then the failure stands. */
async function retry<T>(what: string, op: () => Promise<T>, tries = 6): Promise<T> {
  for (let i = 1; ; i++) {
    try {
      return await op();
    } catch (err) {
      if (i >= tries) throw err;
      console.error(`${what}: ${(err as Error).message.split('\n')[0]}; retrying`);
      await sleep(2000 * i);
    }
  }
}

const api = apiAt(web, '198.51.100.9');
const dep = await api<Manifest>('protocol/deployment');
if (dep.sepolia.chain_id !== sepolia.id) throw new Error(`deployment is on chain ${dep.sepolia.chain_id}, not Sepolia`);
const c = dep.sepolia.contracts;
const account = privateKeyToAccount((key.startsWith('0x') ? key : `0x${key}`) as Hex);
const pub = createPublicClient({ chain: sepolia, transport: http(rpc) });
const wallet = createWalletClient({ account, chain: sepolia, transport: http(rpc) });
const cosmos = await DirectSecp256k1HdWallet.fromMnemonic(mnemonic, { prefix: dep.neutron.chain.bech32_prefix });
const [{ address: cosmosAddress }] = await cosmos.getAccounts();
const cosmosBytes = fromBech32(cosmosAddress, 90).data; // BIP-173's length limit

const file = (dir: 'n2s' | 's2n') => join(out, `testnet-latency-${dir}.jsonl`);
const partFile = (dir: 'n2s' | 's2n') => `${file(dir)}.part`;
/** Rows a stopped run left behind are kept, so it can be started again and finish. */
const done = (dir: 'n2s' | 's2n'): Row[] =>
  existsSync(partFile(dir)) ? readFileSync(partFile(dir), 'utf8').trim().split('\n').filter(Boolean).map((l) => JSON.parse(l)) : [];
const keep = (dir: 'n2s' | 's2n', row: Row) => appendFileSync(partFile(dir), `${JSON.stringify(row)}\n`);

async function neutronToSepolia() {
  for (let i = done('n2s').length + 1; i <= n; i++) {
    const broadcast = Date.now() / 1000;
    // Not retried: a burn whose answer was lost may still be on chain.
    const { hash, messageId } = await burn(api, mnemonic!, account.address, AMOUNT, FEE);
    const deadline = Date.now() + DELIVERY_WAIT_MS;
    const executed = () =>
      pub.readContract({ address: c.inbox, abi: TesseraInboxAbi, functionName: 'executed', args: [messageId] });
    while (!(await retry('executed', executed))) {
      if (Date.now() > deadline) throw new Error(`n2s ${i}: ${messageId} not executed in time`);
      await sleep(2000);
    }
    keep('n2s', { i, id: messageId, tx: `0x${hash.replace(/^0x/, '').toLowerCase()}`, wall: { broadcast, executed: Date.now() / 1000 } });
    console.error(`n2s ${i}/${n} executed`);
  }
}

async function sepoliaToNeutron() {
  const first = done('s2n').length + 1;
  if (first <= n) {
    const approve = await wallet.writeContract({
      address: c.tusdc, abi: TUSDCAbi, functionName: 'approve', args: [c.bridge_vault, AMOUNT * BigInt(n - first + 1)],
    });
    await pub.waitForTransactionReceipt({ hash: approve });
  }
  for (let i = first; i <= n; i++) {
    const next = Date.now() + LOCK_EVERY_MS;
    const broadcast = Date.now() / 1000;
    const tx = await wallet.writeContract({
      address: c.bridge_vault, abi: BridgeVaultAbi, functionName: 'lock',
      args: [AMOUNT, FEE, cosmosBytes.length, pad(toHex(cosmosBytes), { dir: 'right', size: 32 })],
    });
    const receipt = await retry('lock receipt', () => pub.waitForTransactionReceipt({ hash: tx, timeout: 180_000 }));
    if (receipt.status !== 'success') throw new Error(`s2n ${i}: lock ${tx} reverted`);
    const [sent] = parseEventLogs({ abi: TesseraOutboxAbi, eventName: 'MessageSent', logs: receipt.logs });
    keep('s2n', { i, id: sent.args.id, tx, wall: { broadcast } });
    console.error(`s2n ${i}/${n} locked`);
    if (i < n) await sleep(Math.max(0, next - Date.now()));
  }
}

async function evmGas(tx: Hex) {
  const r = await retry('receipt', () => pub.getTransactionReceipt({ hash: tx }));
  return { gas_used: Number(r.gasUsed), effective_gas_price: Number(r.effectiveGasPrice), block: Number(r.blockNumber) };
}

async function cosmosGas(tx: Hex) {
  return retry('cosmos tx', async () => {
    const res = await fetch(`${dep.neutron.chain.rpc}/tx?hash=${tx}`, { signal: AbortSignal.timeout(20_000) });
    const { result } = (await res.json()) as { result?: { height: string; tx_result: { gas_used: string; gas_wanted: string } } };
    if (!result) throw new Error(`no transaction ${tx}`);
    return { gas_used: Number(result.tx_result.gas_used), gas_wanted: Number(result.tx_result.gas_wanted), height: Number(result.height) };
  });
}

/** The website's record once the transfer is executed and every Sepolia step is final. */
async function settled(id: Hex): Promise<Transfer> {
  const deadline = Date.now() + SETTLE_WAIT_MS;
  for (;;) {
    const t = await retry('transfer', () => api<Transfer>(`tusdc/transfers/${id}`));
    if (t.stage === 'executed' && t.sent?.final && t.executed?.final) return t;
    if (Date.now() > deadline) throw new Error(`${id} not executed and final in time`);
    await sleep(15_000);
  }
}

async function record(dir: 'n2s' | 's2n') {
  const lines: string[] = [];
  for (const row of done(dir)) {
    const transfer = await settled(row.id);
    const { proof, sent, executed } = transfer;
    const receipts =
      dir === 'n2s'
        ? {
            burn: await cosmosGas(sent!.tx),
            submitHeader: await evmGas(proof!.submitted!.tx),
            finalize: await evmGas(proof!.finalized!.tx),
            execute: await evmGas(executed!.tx),
          }
        : { lock: await evmGas(sent!.tx), prove: await cosmosGas(proof!.proven!.tx), execute: await cosmosGas(executed!.tx) };
    lines.push(JSON.stringify({ ...row, transfer, receipts }));
  }
  writeFileSync(file(dir), `${lines.join('\n')}\n`);
}

// Each direction finishes on its own: a failure in one does not waste the other's transfers.
const results = await Promise.allSettled([neutronToSepolia(), sepoliaToNeutron()]);
for (const r of results) if (r.status === 'rejected') console.error(r.reason);
if (results.some((r) => r.status === 'rejected')) process.exit(1);
await Promise.all([record('n2s'), record('s2n')]);
