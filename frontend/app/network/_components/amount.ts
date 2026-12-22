import { parseEther } from 'viem';

/** An ETH amount typed by the visitor, as wei, or the reason it is not one. */
export function parseEthInput(raw: string): { wei: bigint } | { error: string } {
  const v = raw.trim();
  if (!/^\d+(\.\d{1,18})?$/.test(v) && !/^\.\d{1,18}$/.test(v)) {
    return { error: 'Enter an amount in ETH, such as 0.5.' };
  }
  const wei = parseEther(v.startsWith('.') ? `0${v}` : v);
  if (wei === BigInt(0)) return { error: 'Enter an amount above zero.' };
  return { wei };
}
