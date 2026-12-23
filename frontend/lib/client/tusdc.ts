import { fromBech32 } from '@cosmjs/encoding';
import { isAddress, parseUnits, toHex, type Hex } from 'viem';

// Pure helpers for the tUSDC forms. The fee cap divisor and the token's decimals come from
// the overview API (read from the contracts); nothing here mirrors a protocol constant.

/** Parses a decimal amount typed by the visitor into base units, or null when it is not one. */
export function parseAmount(text: string, decimals: number): bigint | null {
  const t = text.trim();
  if (!/^\d+(\.\d+)?$/.test(t)) return null;
  const frac = t.split('.')[1] ?? '';
  if (frac.length > decimals) return null;
  return parseUnits(t, decimals);
}

/** The largest executor fee the contracts accept for `amount`: amount / divisor, rounded down. */
export function maxFee(amount: bigint, feeCapDivisor: number): bigint {
  return amount / BigInt(feeCapDivisor);
}

export type Recipient =
  | { ok: true; chain: 'neutron'; length: 20 | 32; word: Hex }
  | { ok: true; chain: 'sepolia'; address: Hex }
  | { ok: false; reason: string };

const BECH32_MAX_LENGTH = 90;

/**
 * A recipient on the destination chain, in the form the source contract takes. On Neutron,
 * BridgeVault.lock takes the address bytes left-aligned in a bytes32 with their length
 * (20 for an account, 32 for a contract); on Sepolia, BridgeMint takes 40 hex digits.
 */
export function parseRecipient(text: string, to: 'neutron' | 'sepolia', chain: { name: string; prefix: string }): Recipient {
  const t = text.trim();
  if (to === 'sepolia') {
    if (!isAddress(t, { strict: false })) return { ok: false, reason: 'Enter a 0x Sepolia address.' };
    if (/^0x0{40}$/i.test(t)) return { ok: false, reason: 'The zero address cannot receive tokens.' };
    return { ok: true, chain: 'sepolia', address: t.toLowerCase() as Hex };
  }
  let decoded: { prefix: string; data: Uint8Array };
  try {
    decoded = fromBech32(t, BECH32_MAX_LENGTH);
  } catch {
    return { ok: false, reason: `Enter a ${chain.prefix}1… address.` };
  }
  if (decoded.prefix !== chain.prefix) return { ok: false, reason: `This is a ${decoded.prefix} address, not a ${chain.name} one.` };
  const n = decoded.data.length;
  if (n !== 20 && n !== 32) return { ok: false, reason: `A ${chain.name} address is 20 or 32 bytes.` };
  if (decoded.data.every((b) => b === 0)) return { ok: false, reason: 'The zero address cannot receive tokens.' };
  const word = new Uint8Array(32);
  word.set(decoded.data);
  return { ok: true, chain: 'neutron', length: n, word: toHex(word) };
}
