import { PubKey } from 'cosmjs-types/cosmos/crypto/secp256k1/keys';
import { SignMode } from 'cosmjs-types/cosmos/tx/signing/v1beta1/signing';
import { AuthInfo, TxBody, TxRaw } from 'cosmjs-types/cosmos/tx/v1beta1/tx';
import { MsgExecuteContract } from 'cosmjs-types/cosmwasm/wasm/v1/tx';
import { sha256 } from 'viem';
import { ApiClientError } from './api';
import type { BurnStatus } from './types';

// The bytes of a BridgeMint Burn that Keplr signs in SIGN_MODE_DIRECT. The server accepts
// only this shape (lib/server/neutron-tx.ts parseBurnTx); neutron-burn.test.ts runs one
// through the other.

export type BurnParams = {
  sender: string; // neutron1… of the signer
  bridgeMint: string;
  denom: string; // factory/<bridge_mint>/tusdc
  amount: bigint; // base units
  fee: bigint; // executor fee in base units, at most amount / feeCapDivisor
  recipient: `0x${string}`; // Sepolia address
};

export type Fee = { gasLimit: bigint; amount: { denom: string; amount: string } };

/** Simulation ignores the signature but needs the gas limit set; the server bounds it. */
export const SIMULATION_GAS = 6_000_000n;

export function burnBody({ sender, bridgeMint, denom, amount, fee, recipient }: BurnParams): Uint8Array {
  if (!/^0x[0-9a-fA-F]{40}$/.test(recipient)) throw new Error('recipient must be a 20-byte EVM address');
  if (amount <= 0n || fee < 0n) throw new Error('amount must be positive and fee not negative');
  const msg = { burn: { recipient: recipient.slice(2).toLowerCase(), fee: fee.toString() } };
  const exec = MsgExecuteContract.fromPartial({
    sender,
    contract: bridgeMint,
    msg: new TextEncoder().encode(JSON.stringify(msg)),
    funds: [{ denom, amount: amount.toString() }],
  });
  return TxBody.encode(
    TxBody.fromPartial({
      messages: [{ typeUrl: '/cosmwasm.wasm.v1.MsgExecuteContract', value: MsgExecuteContract.encode(exec).finish() }],
    }),
  ).finish();
}

export function authInfo(pubKey: Uint8Array, sequence: bigint, fee: Fee): Uint8Array {
  return AuthInfo.encode(
    AuthInfo.fromPartial({
      signerInfos: [
        {
          publicKey: { typeUrl: '/cosmos.crypto.secp256k1.PubKey', value: PubKey.encode({ key: pubKey }).finish() },
          modeInfo: { single: { mode: SignMode.SIGN_MODE_DIRECT } },
          sequence,
        },
      ],
      fee: { gasLimit: fee.gasLimit, amount: [fee.amount] },
    }),
  ).finish();
}

/** TxRaw as base64, the form the server routes take. */
export function txBase64(bodyBytes: Uint8Array, authInfoBytes: Uint8Array, signature: Uint8Array): string {
  const raw = TxRaw.encode(TxRaw.fromPartial({ bodyBytes, authInfoBytes, signatures: [signature] })).finish();
  let s = '';
  for (const b of raw) s += String.fromCharCode(b);
  return btoa(s);
}

/** A transaction's hash, known before it is sent: SHA-256 of its bytes, as nodes and explorers write it. */
export const txHash = (base64: string) => sha256(Uint8Array.from(atob(base64), (c) => c.charCodeAt(0))).slice(2).toUpperCase();

/** How long to wait for the burn's block before handing over to the explorer. */
export const BURN_TIMEOUT_MS = 90_000;
/** How long a refused burn is still looked for: an earlier attempt may have reached the chain. */
export const REFUSED_CHECK_MS = 10_000;
const POLL_MS = 1_500;

export type BurnOutcome =
  | { result: 'committed'; messageId: string }
  | { result: 'failed'; log: string }
  /** The chain or the server refused it, and it is not on chain. */
  | { result: 'refused'; error: ApiClientError }
  /** It may still be included: sending another could burn twice. */
  | { result: 'unknown' };

type BurnIo = {
  broadcast: () => Promise<unknown>;
  status: () => Promise<BurnStatus>;
  sleep?: (ms: number) => Promise<void>;
  now?: () => number;
};

/**
 * Sends a signed burn once and finds out what became of it. A lost answer says nothing about
 * the burn, so only its transaction on chain does; an error answer is believed only after a
 * look for the transaction.
 */
export async function settleBurn({ broadcast, status, sleep = (ms) => new Promise((r) => setTimeout(r, ms)), now = Date.now }: BurnIo): Promise<BurnOutcome> {
  let refused: ApiClientError | null = null;
  try {
    await broadcast();
  } catch (err) {
    if (!(err instanceof ApiClientError)) throw err;
    // Over the rate limit, the request never reached the chain either.
    if (!err.retryable || err.code === 'RATE_LIMITED') refused = err;
  }
  const deadline = now() + (refused ? REFUSED_CHECK_MS : BURN_TIMEOUT_MS);
  while (now() < deadline) {
    await sleep(POLL_MS);
    let s: BurnStatus | null = null;
    try {
      s = await status();
    } catch (err) {
      // A failed status read is not a failed burn: keep looking until the deadline.
      if (!(err instanceof ApiClientError)) throw err;
    }
    if (s?.status === 'committed') return { result: 'committed', messageId: s.messageId };
    if (s?.status === 'failed') return { result: 'failed', log: s.log };
  }
  return refused ? { result: 'refused', error: refused } : { result: 'unknown' };
}
