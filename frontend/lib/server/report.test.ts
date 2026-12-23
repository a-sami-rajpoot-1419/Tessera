import { readFileSync } from 'node:fs';
import path from 'node:path';
import { privateKeyToAccount } from 'viem/accounts';
import { describe, expect, it } from 'vitest';
import { ApiError } from './errors';
import { REPORT_TYPES, reportDomain, verifyEnvelope } from './report';

// Produced by relayer/internal/report (Go); verifying it here proves both sides hash the
// same EIP-712 struct.
const vector = JSON.parse(readFileSync(path.resolve(__dirname, '../../../test-vectors/relayer-report.json'), 'utf8'));

const ctx = {
  network: 'testnet',
  chainId: vector.domain.chainId as number,
  bondManager: vector.domain.verifyingContract as `0x${string}`,
  nowSeconds: vector.report.issuedAt as number,
  bech32Prefix: 'neutron',
};

const envelope = (over: Record<string, unknown> = {}, report: Record<string, unknown> = {}) => ({
  network: 'testnet',
  report: { ...vector.report, ...report },
  signer: vector.signer,
  signature: vector.signature,
  ...over,
});

async function code(p: Promise<unknown>): Promise<string> {
  const e = await p.then(
    () => null,
    (err) => err,
  );
  expect(e).toBeInstanceOf(ApiError);
  return (e as ApiError).code;
}

describe('verifyEnvelope', () => {
  it('accepts the report the Go relayer signed', async () => {
    const v = await verifyEnvelope(envelope(), ctx);
    expect(v.signer).toBe(vector.signer);
    expect(v.neutronAddress).toHaveLength(20);
    expect(v.issuedAt.getTime()).toBe(vector.report.issuedAt * 1000);
  });

  it('produces the same signature as Go from the same key', async () => {
    const account = privateKeyToAccount(vector.private_key);
    const sig = await account.signTypedData({
      domain: reportDomain(ctx.chainId, ctx.bondManager),
      types: REPORT_TYPES,
      primaryType: 'RelayerReport',
      message: {
        ...vector.report,
        sepoliaBlock: BigInt(vector.report.sepoliaBlock),
        neutronHeight: BigInt(vector.report.neutronHeight),
        issuedAt: BigInt(vector.report.issuedAt),
      },
    });
    expect(sig).toBe(vector.signature);
  });

  it('refuses a report changed after signing', async () => {
    expect(await code(verifyEnvelope(envelope({}, { sepoliaBlock: vector.report.sepoliaBlock + 1 }), ctx))).toBe('INVALID_SIGNATURE');
    expect(await code(verifyEnvelope(envelope({}, { roles: ['indexer'] }), ctx))).toBe('INVALID_SIGNATURE');
  });

  it('refuses a signature for another deployment', async () => {
    const other = { ...ctx, bondManager: '0x00000000000000000000000000000000000000b1' as const };
    expect(await code(verifyEnvelope(envelope(), other))).toBe('INVALID_SIGNATURE');
    expect(await code(verifyEnvelope(envelope(), { ...ctx, chainId: 1 }))).toBe('INVALID_SIGNATURE');
  });

  it('refuses a signer that did not sign', async () => {
    const e = envelope({ signer: '0x00000000000000000000000000000000000000c1' });
    expect(await code(verifyEnvelope(e, ctx))).toBe('INVALID_SIGNATURE');
  });

  it('refuses old and future reports before any chain read', async () => {
    expect(await code(verifyEnvelope(envelope(), { ...ctx, nowSeconds: ctx.nowSeconds + 301 }))).toBe('STALE_REPORT');
    expect(await code(verifyEnvelope(envelope(), { ...ctx, nowSeconds: ctx.nowSeconds - 121 }))).toBe('STALE_REPORT');
  });

  it('refuses malformed input with a reason', async () => {
    for (const [e, reason] of [
      [envelope({}, { roles: ['minter'] }), /roles/],
      [envelope({}, { roles: ['watcher', 'watcher'] }), /repeat/],
      [envelope({}, { operator: 'Operator A' }), /operator/],
      [envelope({}, { neutronAddress: 'cosmos1xyz' }), /neutronAddress/],
      [envelope({ signature: '0x1234' }), /signature/],
      [envelope({ extra: true }), /Invalid report/],
      [envelope({ network: 'mainnet' }), /testnet network/],
    ] as const) {
      const err = await verifyEnvelope(e, ctx).catch((x) => x);
      expect(err).toBeInstanceOf(ApiError);
      expect((err as ApiError).code).toBe('BAD_REQUEST');
      expect((err as ApiError).message).toMatch(reason);
    }
  });
});
