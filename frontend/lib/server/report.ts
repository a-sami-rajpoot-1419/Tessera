import 'server-only';
import { getAddress, isAddress, recoverTypedDataAddress, type Address, type Hex } from 'viem';
import { z } from 'zod';
import { ApiError } from './errors';
import { neutronBytes } from './manifest';

// Verifies a relayer's signed report (relayer/internal/report). The EIP-712 struct here and
// there must hash identically; test-vectors/relayer-report.json pins it on both sides.

export const DOMAIN_NAME = 'Tessera Relayer Report';
export const DOMAIN_VERSION = '1';

export const REPORT_TYPES = {
  RelayerReport: [
    { name: 'operator', type: 'string' },
    { name: 'roles', type: 'string[]' },
    { name: 'version', type: 'string' },
    { name: 'neutronAddress', type: 'string' },
    { name: 'sepoliaBlock', type: 'uint64' },
    { name: 'neutronHeight', type: 'uint64' },
    { name: 'issuedAt', type: 'uint64' },
  ],
} as const;

export const ROLES = ['header-relay', 'watcher', 'eth-updater', 'executor', 'indexer'] as const;

// Same bounds as the database checks in 0002_tables.sql and 0005_web.sql.
const uint = z.number().int().nonnegative().max(Number.MAX_SAFE_INTEGER);

export const envelopeSchema = z.strictObject({
  network: z.string().regex(/^[a-z0-9][a-z0-9-]{0,31}$/),
  report: z.strictObject({
    operator: z.string().regex(/^[a-z0-9][a-z0-9_-]{0,62}$/, 'operator must be a lowercase slug'),
    roles: z
      .array(z.enum(ROLES))
      .min(1)
      .max(ROLES.length)
      .refine((r) => new Set(r).size === r.length, 'roles must not repeat'),
    version: z.string().regex(/^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$/),
    neutronAddress: z.string().max(90),
    sepoliaBlock: uint,
    neutronHeight: uint,
    issuedAt: uint,
  }),
  signer: z.string().refine((a) => isAddress(a, { strict: false }), 'signer must be an EVM address'),
  signature: z.string().regex(/^0x[0-9a-fA-F]{130}$/, 'signature must be 65 bytes of hex'),
});

export type Envelope = z.infer<typeof envelopeSchema>;

export type Verified = {
  signer: Address;
  neutronAddress: Uint8Array | null;
  report: Envelope['report'];
  issuedAt: Date;
};

// The database refuses the same window (record_relayer_report); checking first avoids a
// chain read for a report it would refuse anyway.
export const MAX_AHEAD_S = 120;
export const MAX_AGE_S = 300;

export function reportDomain(chainId: number, bondManager: Address) {
  return { name: DOMAIN_NAME, version: DOMAIN_VERSION, chainId, verifyingContract: bondManager } as const;
}

/** Parses, checks freshness and recovers the signer. Throws ApiError on any failure. */
export async function verifyEnvelope(
  body: unknown,
  ctx: { network: string; bech32Prefix: string; chainId: number; bondManager: Address; nowSeconds: number },
): Promise<Verified> {
  const parsed = envelopeSchema.safeParse(body);
  if (!parsed.success) {
    const first = parsed.error.issues[0];
    throw new ApiError('BAD_REQUEST', `Invalid report: ${first.path.join('.')} ${first.message}`);
  }
  const e = parsed.data;
  if (e.network !== ctx.network) throw new ApiError('BAD_REQUEST', `This website serves the ${ctx.network} network.`);

  let neutronAddress: Uint8Array | null = null;
  if (e.report.neutronAddress !== '') {
    try {
      neutronAddress = neutronBytes(e.report.neutronAddress, ctx.bech32Prefix);
    } catch {
      throw new ApiError('BAD_REQUEST', 'Invalid report: report.neutronAddress is not an address on the Cosmos chain');
    }
  }
  const age = ctx.nowSeconds - e.report.issuedAt;
  if (age > MAX_AGE_S || -age > MAX_AHEAD_S) {
    throw new ApiError('STALE_REPORT', 'The report’s issuedAt is too far from the current time. Check the relayer’s clock.');
  }

  let recovered: Address;
  try {
    recovered = await recoverTypedDataAddress({
      domain: reportDomain(ctx.chainId, ctx.bondManager),
      types: REPORT_TYPES,
      primaryType: 'RelayerReport',
      message: {
        ...e.report,
        sepoliaBlock: BigInt(e.report.sepoliaBlock),
        neutronHeight: BigInt(e.report.neutronHeight),
        issuedAt: BigInt(e.report.issuedAt),
      },
      signature: e.signature as Hex,
    });
  } catch {
    throw new ApiError('INVALID_SIGNATURE', 'The signature does not verify.');
  }
  const signer = getAddress(e.signer);
  if (recovered !== signer) throw new ApiError('INVALID_SIGNATURE', 'The signature was not made by the signer named in the report.');
  return { signer, neutronAddress, report: e.report, issuedAt: new Date(e.report.issuedAt * 1000) };
}
