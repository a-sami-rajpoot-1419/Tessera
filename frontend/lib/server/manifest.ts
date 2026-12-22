import 'server-only';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fromBech32 } from '@cosmjs/encoding';
import { getAddress, isAddress, keccak256, toBytes, zeroAddress, type Address, type Hex } from 'viem';
import { z } from 'zod';

// deployments/<network>.json, validated by the same rules as relayer/internal/deployments:
// unknown fields refused, domains recomputed, no zero or malformed address.

export const FORMAT_VERSION = 2;
export const NEUTRON_PREFIX = 'neutron';
const NETWORK_NAME = /^[a-z0-9][a-z0-9-]{0,31}$/;
// BIP-173's limit on a bech32 string. A 32-byte neutron contract address is 66 characters.
const BECH32_MAX_LENGTH = 90;

export const domainOf = (caip2: string): Hex => keccak256(toBytes(caip2));

/** Decodes a neutron1… address to its bytes: 20 for accounts, 32 for contracts. */
export function neutronBytes(addr: string): Uint8Array {
  const { prefix, data } = fromBech32(addr, BECH32_MAX_LENGTH);
  if (prefix !== NEUTRON_PREFIX) throw new Error(`prefix is ${prefix}, expected ${NEUTRON_PREFIX}`);
  if (data.length !== 20 && data.length !== 32) throw new Error(`is ${data.length} bytes, expected 20 or 32`);
  return data;
}

const hash32 = z.string().regex(/^0x[0-9a-fA-F]{64}$/, 'must be 32 bytes of hex');
const evmAddress = z
  .string()
  .refine((a) => isAddress(a, { strict: false }), 'must be an EVM address')
  .transform((a) => getAddress(a))
  .refine((a) => a !== zeroAddress, 'must not be the zero address');
const neutronContract = z.string().superRefine((a, ctx) => {
  try {
    if (neutronBytes(a).length !== 32) ctx.addIssue({ code: 'custom', message: 'a contract address is 32 bytes' });
  } catch (e) {
    ctx.addIssue({ code: 'custom', message: `not a neutron address: ${(e as Error).message}` });
  }
});
const height = z.number().int().nonnegative().max(Number.MAX_SAFE_INTEGER);

const schema = z
  .strictObject({
    network: z.string().regex(NETWORK_NAME),
    version: z.literal(FORMAT_VERSION),
    sepolia: z.strictObject({
      chain_id: z.number().int().positive().max(Number.MAX_SAFE_INTEGER),
      domain: hash32,
      start_block: height,
      contracts: z.strictObject({
        outbox: evmAddress,
        inbox: evmAddress,
        tendermint_light_client: evmAddress,
        bond_manager: evmAddress,
        bridge_vault: evmAddress,
        tusdc: evmAddress,
      }),
    }),
    neutron: z.strictObject({
      chain_id: z.string().min(1).regex(/^\S+$/),
      domain: hash32,
      start_height: height.min(1),
      contracts: z.strictObject({
        outbox: neutronContract,
        inbox: neutronContract,
        eth_light_client: neutronContract,
        bridge_mint: neutronContract,
      }),
    }),
  })
  .superRefine((d, ctx) => {
    const sep = domainOf(`eip155:${d.sepolia.chain_id}`);
    if (d.sepolia.domain.toLowerCase() !== sep) {
      ctx.addIssue({ code: 'custom', path: ['sepolia', 'domain'], message: `is not keccak256("eip155:${d.sepolia.chain_id}")` });
    }
    const neu = domainOf(`cosmos:${d.neutron.chain_id}`);
    if (d.neutron.domain.toLowerCase() !== neu) {
      ctx.addIssue({ code: 'custom', path: ['neutron', 'domain'], message: `is not keccak256("cosmos:${d.neutron.chain_id}")` });
    }
  });

export type Deployment = z.infer<typeof schema>;
export type SepoliaContract = keyof Deployment['sepolia']['contracts'];
export type { Address };

/** Validates a manifest's JSON text; the error lists every problem. */
export function parseDeployment(text: string): Deployment {
  let json: unknown;
  try {
    json = JSON.parse(text);
  } catch {
    throw new Error('deployment manifest is not valid JSON');
  }
  const r = schema.safeParse(json);
  if (!r.success) {
    throw new Error(`deployment manifest is invalid: ${r.error.issues.map((i) => `${i.path.join('.')}: ${i.message}`).join('; ')}`);
  }
  return r.data;
}

/** Reads and validates dir/<network>.json. */
export async function loadDeployment(dir: string, network: string): Promise<Deployment> {
  if (!NETWORK_NAME.test(network)) throw new Error('network name is invalid');
  const file = path.join(dir, `${network}.json`);
  const d = parseDeployment(await readFile(file, 'utf8'));
  if (d.network !== network) throw new Error(`${file}: network is ${d.network}, expected ${network}`);
  return d;
}
