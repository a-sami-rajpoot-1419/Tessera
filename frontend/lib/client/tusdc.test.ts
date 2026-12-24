import { toBech32 } from '@cosmjs/encoding';
import { describe, expect, it } from 'vitest';
import { maxFee, parseAmount, parseRecipient } from './tusdc';

describe('parseAmount', () => {
  it('reads decimals into base units', () => {
    expect(parseAmount('200', 18)).toBe(200n * 10n ** 18n);
    expect(parseAmount(' 0.5 ', 6)).toBe(500_000n);
  });
  it('refuses what is not a plain decimal or has too many decimals', () => {
    for (const t of ['', '-1', '1e3', '1.', '.5', '0x10', '1,000', '1.0000001']) {
      expect(parseAmount(t, 6), t).toBeNull();
    }
  });
});

describe('maxFee', () => {
  it('rounds the cap down like the contracts (fee <= amount / divisor)', () => {
    expect(maxFee(200n, 100)).toBe(2n);
    expect(maxFee(199n, 100)).toBe(1n);
    expect(maxFee(99n, 100)).toBe(0n);
  });
});

describe('parseRecipient', () => {
  const chain = { name: 'Neutron', prefix: 'neutron' };
  const account = Uint8Array.from({ length: 20 }, (_, i) => i + 1);
  const contract = Uint8Array.from({ length: 32 }, (_, i) => 255 - i);

  it('left-aligns a 20-byte Neutron account in a bytes32', () => {
    const r = parseRecipient(toBech32('neutron', account), 'neutron', chain);
    expect(r).toEqual({
      ok: true,
      chain: 'neutron',
      length: 20,
      word: `0x${Buffer.from(account).toString('hex')}${'00'.repeat(12)}`,
    });
  });
  it('takes a 32-byte contract address whole', () => {
    const r = parseRecipient(toBech32('neutron', contract), 'neutron', chain);
    expect(r).toMatchObject({ ok: true, length: 32, word: `0x${Buffer.from(contract).toString('hex')}` });
  });
  it('refuses another prefix, a bad checksum, a zero address or another length', () => {
    expect(parseRecipient(toBech32('cosmos', account), 'neutron', chain).ok).toBe(false);
    const good = toBech32('neutron', account);
    expect(parseRecipient(`${good.slice(0, -1)}${good.endsWith('q') ? 'p' : 'q'}`, 'neutron', chain).ok).toBe(false);
    expect(parseRecipient('neutron1abc', 'neutron', chain)).toMatchObject({ reason: expect.stringMatching(/typing mistake/) });
    expect(parseRecipient('hello', 'neutron', chain)).toMatchObject({ reason: 'Enter a neutron1… address.' });
    expect(parseRecipient(toBech32('neutron', new Uint8Array(20)), 'neutron', chain).ok).toBe(false);
    expect(parseRecipient(toBech32('neutron', new Uint8Array(16).fill(1)), 'neutron', chain).ok).toBe(false);
  });
  it('takes a Sepolia address in any case and refuses the zero address', () => {
    expect(parseRecipient('0xABCDEF0123456789ABCDEF0123456789ABCDEF01', 'sepolia', chain)).toEqual({
      ok: true,
      chain: 'sepolia',
      address: '0xabcdef0123456789abcdef0123456789abcdef01',
    });
    expect(parseRecipient(`0x${'0'.repeat(40)}`, 'sepolia', chain).ok).toBe(false);
    expect(parseRecipient('neutron1xyz', 'sepolia', chain).ok).toBe(false);
  });

  it('refuses a mixed-case address whose checksum is wrong', () => {
    const good = '0x70997970C51812dc3A010C7d01b50e0d17dc79C8';
    expect(parseRecipient(good, 'sepolia', chain).ok).toBe(true);
    expect(parseRecipient(good.toLowerCase(), 'sepolia', chain).ok).toBe(true);
    expect(parseRecipient(good.replace('C8', 'c8'), 'sepolia', chain)).toMatchObject({ ok: false, reason: expect.stringMatching(/typing mistake/) });
  });

  it('refuses the bridge’s own contracts, however they are written', () => {
    const tusdc = '0x70997970C51812dc3A010C7d01b50e0d17dc79C8';
    expect(parseRecipient(tusdc.toLowerCase(), 'sepolia', chain, [tusdc]).ok).toBe(false);
    const mint = toBech32('neutron', new Uint8Array(32).fill(3));
    expect(parseRecipient(mint, 'neutron', chain, [mint]).ok).toBe(false);
    expect(parseRecipient(mint, 'neutron', chain).ok).toBe(true);
  });
});

it('refuses an amount no token has', () => {
  expect(parseAmount('9'.repeat(40), 6)).not.toBeNull();
  expect(parseAmount('9'.repeat(41), 6)).toBeNull();
});
