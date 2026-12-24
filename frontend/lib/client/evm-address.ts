import { getAddress, isAddress, type Address } from 'viem';

/**
 * A 0x address typed by a visitor. Mixed case carries a checksum (EIP-55), so an address whose
 * case does not match it was mistyped. All-lower and all-upper case carry none.
 */
export function parseEvmAddress(text: string): { address: Address } | { error: string } {
  const t = text.trim();
  if (!isAddress(t, { strict: false })) return { error: 'Enter a 0x Sepolia address.' };
  const digits = t.slice(2);
  const plain = digits === digits.toLowerCase() || digits === digits.toUpperCase();
  if (!plain && !isAddress(t)) return { error: 'Check the address: it has a typing mistake.' };
  return { address: getAddress(t.toLowerCase()) };
}
