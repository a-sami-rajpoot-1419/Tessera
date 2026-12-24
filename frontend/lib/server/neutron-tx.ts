import 'server-only';
import { BaseAccount } from 'cosmjs-types/cosmos/auth/v1beta1/auth';
import { QueryAccountRequest, QueryAccountResponse } from 'cosmjs-types/cosmos/auth/v1beta1/query';
import { QueryBalanceRequest, QueryBalanceResponse } from 'cosmjs-types/cosmos/bank/v1beta1/query';
import { SimulateRequest, SimulateResponse } from 'cosmjs-types/cosmos/tx/v1beta1/service';
import { AuthInfo, TxBody, TxRaw } from 'cosmjs-types/cosmos/tx/v1beta1/tx';
import { MsgExecuteContract } from 'cosmjs-types/cosmwasm/wasm/v1/tx';
import { ApiError } from './errors';
import { gasFee, neutronBytes, type Deployment } from './manifest';
import { abciQuery, broadcastTxSync, txByHash } from './neutron';
import { FEE_CAP_DIVISOR } from './tusdc';

// A visitor's Neutron → Sepolia burn, signed in Keplr. The browser reaches no RPC node
// (the CSP allows only this site), so the server reads the account, simulates and
// broadcasts for it. Broadcasting is limited to one BridgeMint Burn of this deployment:
// the route is not a general relay for Neutron transactions.

/** Simulated gas × 13/10: execution can use slightly more than simulation. */
export const GAS_ADJUSTMENT = { numerator: 13n, denominator: 10n } as const;
/** Gas above this is not a burn; the relayer uses the same bound for its largest call. */
export const MAX_GAS = 6_000_000n;
/** A signed burn is well under 1 KiB; anything larger is refused before decoding. */
export const MAX_TX_BYTES = 4096;
const MAX_MEMO = 256;
const EXECUTE_URL = '/cosmwasm.wasm.v1.MsgExecuteContract';
const SECP256K1_PUBKEY_URL = '/cosmos.crypto.secp256k1.PubKey';
const EVENT_SENT = 'wasm-tessera_message_sent';
const UINT = /^(0|[1-9][0-9]{0,38})$/;
const EVM_HEX = /^[0-9a-f]{40}$/;
const TX_HASH = /^[0-9A-Fa-f]{64}$/;

const short = (log: string) => (log.length > 300 ? `${log.slice(0, 300)}…` : log);

type CosmosChain = Deployment['neutron']['chain'];

function neutronAddress(raw: string, prefix: string): string {
  try {
    neutronBytes(raw, prefix);
    return raw;
  } catch {
    throw new ApiError('BAD_REQUEST', `This is not a ${prefix}1 address.`);
  }
}

/** The Cosmos SDK's error code for a key, here an account, that does not exist. */
const ACCOUNT_NOT_FOUND = 22;

/** Account number, sequence and the two balances a burn needs. */
export async function neutronAccount(address: string, wrappedDenom: string, chain: CosmosChain) {
  const addr = neutronAddress(address, chain.bech32_prefix);
  const balance = async (denom: string) => {
    const r = await abciQuery('/cosmos.bank.v1beta1.Query/Balance', QueryBalanceRequest.encode({ address: addr, denom }).finish());
    if (r.code !== 0) throw new ApiError('CHAIN_UNAVAILABLE', `${chain.name} did not return the balance.`, 15);
    return QueryBalanceResponse.decode(r.value).balance?.amount ?? '0';
  };
  const [acc, wrapped, gas] = await Promise.all([
    abciQuery('/cosmos.auth.v1beta1.Query/Account', QueryAccountRequest.encode({ address: addr }).finish()),
    balance(wrappedDenom),
    balance(chain.fee_denom),
  ]);
  let account: { number: string; sequence: string } | null = null;
  if (acc.code === 0) {
    const any = QueryAccountResponse.decode(acc.value).account;
    if (any?.typeUrl !== '/cosmos.auth.v1beta1.BaseAccount') {
      throw new ApiError('BAD_REQUEST', 'This account type cannot sign a burn from the website.');
    }
    const b = BaseAccount.decode(any.value);
    account = { number: b.accountNumber.toString(), sequence: b.sequence.toString() };
  } else if (acc.code !== ACCOUNT_NOT_FOUND) {
    throw new ApiError('CHAIN_UNAVAILABLE', `${chain.name} did not return the account.`, 15);
  }
  // An address that never received funds has no account yet, and cannot pay gas.
  return { address: addr, account, balances: { wrapped, gas }, feeDenom: chain.fee_denom };
}

export type BurnTx = { sender: string; recipient: string; amount: bigint; fee: bigint; gasLimit: bigint };

function b64Tx(raw: unknown): Uint8Array {
  if (typeof raw !== 'string' || raw.length === 0 || raw.length > Math.ceil(MAX_TX_BYTES / 3) * 4) {
    throw new ApiError('BAD_REQUEST', 'tx must be a base64 transaction of at most 4096 bytes.');
  }
  if (!/^[A-Za-z0-9+/]+={0,2}$/.test(raw)) throw new ApiError('BAD_REQUEST', 'tx is not base64.');
  return new Uint8Array(Buffer.from(raw, 'base64'));
}

/**
 * Decodes a signed (or, for simulation, unsigned) transaction and refuses anything but one
 * Burn on this deployment's BridgeMint, sent with the wrapped denom and within the fee cap.
 */
export function parseBurnTx(raw: unknown, bridgeMint: string, wrappedDenom: string): BurnTx & { bytes: Uint8Array } {
  const bytes = b64Tx(raw);
  const bad = (why: string): never => {
    throw new ApiError('BAD_REQUEST', `Not a tUSDC burn: ${why}.`);
  };
  let tx: TxRaw;
  let body: TxBody;
  let auth: AuthInfo;
  try {
    tx = TxRaw.decode(bytes);
    body = TxBody.decode(tx.bodyBytes);
    auth = AuthInfo.decode(tx.authInfoBytes);
  } catch {
    return bad('the transaction does not decode');
  }
  if (tx.signatures.length !== 1) bad('it needs exactly one signature');
  if (body.messages.length !== 1 || body.messages[0].typeUrl !== EXECUTE_URL) bad('it must hold one contract call');
  if (body.extensionOptions.length || body.nonCriticalExtensionOptions.length) bad('extension options are not allowed');
  if (body.memo.length > MAX_MEMO) bad('the memo is too long');
  if (auth.signerInfos.length !== 1 || auth.signerInfos[0].publicKey?.typeUrl !== SECP256K1_PUBKEY_URL) {
    bad('it needs one secp256k1 signer');
  }
  const gasLimit = auth.fee?.gasLimit ?? 0n;
  if (gasLimit <= 0n || gasLimit > MAX_GAS) bad(`the gas limit must be between 1 and ${MAX_GAS}`);

  let exec: MsgExecuteContract;
  try {
    exec = MsgExecuteContract.decode(body.messages[0].value);
  } catch {
    return bad('the contract call does not decode');
  }
  if (exec.contract !== bridgeMint) bad('it calls another contract');
  let msg: unknown;
  try {
    msg = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(exec.msg));
  } catch {
    return bad('the contract message is not JSON');
  }
  const burn = (msg as { burn?: { recipient?: unknown; fee?: unknown } } | null)?.burn;
  if (
    !msg ||
    typeof msg !== 'object' ||
    Object.keys(msg).length !== 1 ||
    !burn ||
    typeof burn !== 'object' ||
    Object.keys(burn).length !== 2 ||
    typeof burn.recipient !== 'string' ||
    !EVM_HEX.test(burn.recipient) ||
    typeof burn.fee !== 'string' ||
    !UINT.test(burn.fee)
  ) {
    bad('the message must be {"burn":{"recipient":<20-byte hex>,"fee":<amount>}}');
  }
  const [coin, ...more] = exec.funds;
  if (!coin || more.length || coin.denom !== wrappedDenom || !UINT.test(coin.amount) || coin.amount === '0') {
    bad(`send exactly one non-zero coin of ${wrappedDenom}`);
  }
  const amount = BigInt(coin.amount);
  const fee = BigInt((burn as { fee: string }).fee);
  if (fee * BigInt(FEE_CAP_DIVISOR) > amount) bad(`the fee is above 1/${FEE_CAP_DIVISOR} of the amount`);
  return { bytes, sender: exec.sender, recipient: `0x${(burn as { recipient: string }).recipient}`, amount, fee, gasLimit };
}

/** Gas the burn would use, and the gas limit and fee to sign with. A contract error is thrown. */
export async function simulateBurn(raw: unknown, bridgeMint: string, wrappedDenom: string, chain: CosmosChain) {
  const { bytes } = parseBurnTx(raw, bridgeMint, wrappedDenom);
  const r = await abciQuery('/cosmos.tx.v1beta1.Service/Simulate', SimulateRequest.encode({ txBytes: bytes }).finish());
  if (r.code !== 0) throw new ApiError('TX_REJECTED', `${chain.name} rejected the burn in simulation: ${short(r.log)}`);
  const used = SimulateResponse.decode(r.value).gasInfo?.gasUsed ?? 0n;
  if (used === 0n) throw new ApiError('CHAIN_UNAVAILABLE', `${chain.name} returned no gas estimate.`, 15);
  const gasLimit = (used * GAS_ADJUSTMENT.numerator + GAS_ADJUSTMENT.denominator - 1n) / GAS_ADJUSTMENT.denominator;
  if (gasLimit > MAX_GAS) throw new ApiError('TX_REJECTED', `The burn needs ${gasLimit} gas, above the ${MAX_GAS} limit.`);
  const fee = gasFee(chain.gas_price, gasLimit);
  return { gasUsed: used.toString(), gasLimit: gasLimit.toString(), fee: { denom: chain.fee_denom, amount: fee.toString() } };
}

/** Broadcasts a signed burn; the hash once a node accepted it. */
export async function broadcastBurn(raw: unknown, bridgeMint: string, wrappedDenom: string, chain: CosmosChain) {
  const { bytes } = parseBurnTx(raw, bridgeMint, wrappedDenom);
  const r = await broadcastTxSync(bytes);
  if (r.code !== 0) throw new ApiError('TX_REJECTED', `${chain.name} rejected the burn: ${short(r.log)}`);
  return { hash: r.hash };
}

/** Where a broadcast burn is: pending, failed, or committed with the message it sent. */
export async function burnStatus(hash: string, outbox: string) {
  if (!TX_HASH.test(hash)) throw new ApiError('BAD_REQUEST', 'A transaction hash is 32 bytes of hex.');
  const tx = await txByHash(hash);
  if (!tx) return { status: 'pending' as const };
  if (tx.code !== 0) return { status: 'failed' as const, height: tx.height, log: short(tx.log) };
  const sent = tx.events.find(
    (e) => e.type === EVENT_SENT && e.attributes.some((a) => a.key === '_contract_address' && a.value === outbox),
  );
  const id = sent?.attributes.find((a) => a.key === 'id')?.value;
  if (!id || !/^[0-9a-f]{64}$/.test(id)) {
    throw new ApiError('INTERNAL', 'The burn committed but its message ID was not found in the events.');
  }
  return { status: 'committed' as const, height: tx.height, messageId: `0x${id}` };
}
