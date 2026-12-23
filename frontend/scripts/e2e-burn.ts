// One Neutron → Sepolia burn through the website's API (scripts/burn.ts). Used by
// scripts/devnet/e2e.sh. Prints the message ID.
//
// Usage: E2E_MNEMONIC=... node scripts/e2e-burn.ts <web-url> <client-ip> <recipient 0x…> <amount> <fee>

import { apiAt, burn } from './burn.ts';

const [web, clientIp, recipient, amount, fee] = process.argv.slice(2);
const mnemonic = process.env.E2E_MNEMONIC;
if (!web || !clientIp || !recipient?.startsWith('0x') || !amount || !fee || !mnemonic) {
  console.error('usage: E2E_MNEMONIC=... node scripts/e2e-burn.ts <web-url> <client-ip> <recipient> <amount> <fee>');
  process.exit(2);
}

const { messageId } = await burn(apiAt(web, clientIp), mnemonic, recipient as `0x${string}`, BigInt(amount), BigInt(fee));
console.log(messageId);
