import { PubKey } from 'cosmjs-types/cosmos/crypto/secp256k1/keys';
import { SignMode } from 'cosmjs-types/cosmos/tx/signing/v1beta1/signing';
import { AuthInfo, TxBody, TxRaw } from 'cosmjs-types/cosmos/tx/v1beta1/tx';
import { MsgExecuteContract } from 'cosmjs-types/cosmwasm/wasm/v1/tx';
import { sha256 } from 'viem';

// The bytes of a BridgeMint Burn that Keplr signs in SIGN_MODE_DIRECT. The server accepts
// only this shape (lib/server/neutron-tx.ts parseBurnTx); neutron-burn.test.ts runs one
// through the other. No imports from this project: the test and benchmark scripts load this
// file with plain Node, which does not resolve them.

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
