import { parseEther } from 'viem';
import { AMOUNT_MAX_CHARS } from '@/lib/client/tusdc';

/** An ETH amount typed by the visitor, as wei, or the reason it is not one. */
export function parseEthInput(raw: string): { wei: bigint } | { error: string } {
  const v = raw.trim();
  if (v.length > AMOUNT_MAX_CHARS || (!/^\d+(\.\d{1,18})?$/.test(v) && !/^\.\d{1,18}$/.test(v))) {
    return { error: 'Enter an amount in ETH, such as 0.5.' };
  }
  const wei = parseEther(v.startsWith('.') ? `0${v}` : v);
  if (wei === BigInt(0)) return { error: 'Enter an amount above zero.' };
  return { wei };
}
