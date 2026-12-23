import 'server-only';
import bundled from '@/data/deployment.json';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fromBech32 } from '@cosmjs/encoding';
import { getAddress, isAddress, keccak256, toBytes, zeroAddress, type Address, type Hex } from 'viem';
import { z } from 'zod';

// deployments/<network>.json, validated by the same rules as relayer/internal/deployments:
// unknown fields refused, domains recomputed, no zero or malformed address.

export const FORMAT_VERSION = 2;
const NETWORK_NAME = /^[a-z0-9][a-z0-9-]{0,31}$/;
// BIP-173's limit on a bech32 string. A 32-byte neutron contract address is 66 characters.
const BECH32_MAX_LENGTH = 90;

export const domainOf = (caip2: string): Hex => keccak256(toBytes(caip2));

/** Decodes an address of the CosmWasm chain to its bytes: 20 for accounts, 32 for contracts. */
export function neutronBytes(addr: string, want: string): Uint8Array {
  const { prefix, data } = fromBech32(addr, BECH32_MAX_LENGTH);
  if (prefix !== want) throw new Error(`prefix is ${prefix}, expected ${want}`);
  if (data.length !== 20 && data.length !== 32) throw new Error(`is ${data.length} bytes, expected 20 or 32`);
  return data;
}

const hash32 = z.string().regex(/^0x[0-9a-fA-F]{64}$/, 'must be 32 bytes of hex');
const evmAddress = z
  .string()
  .refine((a) => isAddress(a, { strict: false }), 'must be an EVM address')
  .transform((a) => getAddress(a))
  .refine((a) => a !== zeroAddress, 'must not be the zero address');
/** A decimal gas price as an exact fraction. */
function gasPriceFraction(price: string) {
  const [whole, frac = ''] = price.split('.');
  return { numerator: BigInt(whole + frac), denominator: 10n ** BigInt(frac.length) };
}

/** The fee for gas units at a manifest gas price, rounded up like the relayer's. */
export function gasFee(price: string, gas: bigint): bigint {
  const { numerator, denominator } = gasPriceFraction(price);
  return (gas * numerator + denominator - 1n) / denominator;
}

// At most 10^12 in its smallest digit: the relayer's limit, which keeps fees in a uint64.
// It stays a string: operators download this manifest and give it to the relayer as it is.
const gasPrice = z
  .string()
  .regex(/^(0|[1-9]\d{0,12})(\.\d{1,9})?$/, { error: 'must be a decimal number', abort: true })
  .refine((s) => {
    const { numerator } = gasPriceFraction(s);
    return numerator > 0n && numerator <= 10n ** 12n;
  }, 'is out of range');
const publicUrl = z.url({ protocol: /^https$/ }).refine((u) => {
  const { username, password } = new URL(u);
  return !username && !password;
}, 'must not hold credentials');
// What differs between the chains that can host the CosmWasm side (relayer CosmosChain).
const cosmosChain = z
  .strictObject({
    name: z.string().regex(/^[A-Za-z0-9][A-Za-z0-9 .-]{0,31}$/),
    bech32_prefix: z.string().regex(/^[a-z]{1,20}$/),
    fee_denom: z.string().regex(/^[a-zA-Z][a-zA-Z0-9/:._-]{2,127}$/),
    fee_symbol: z.string().regex(/^[A-Z0-9]{1,16}$/),
    fee_decimals: z.number().int().min(0).max(18),
    gas_price: gasPrice,
    rpc: publicUrl.optional(),
    rest: publicUrl.optional(),
    explorer_tx: publicUrl.optional(),
  })
  .refine((c) => !c.rpc === !c.rest, 'needs both rpc and rest, or neither');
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
      chain: cosmosChain,
      contracts: z.strictObject({
        outbox: z.string(),
        inbox: z.string(),
        eth_light_client: z.string(),
        bridge_mint: z.string(),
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
    for (const [name, a] of Object.entries(d.neutron.contracts)) {
      const path = ['neutron', 'contracts', name];
      try {
        if (neutronBytes(a, d.neutron.chain.bech32_prefix).length !== 32) {
          ctx.addIssue({ code: 'custom', path, message: 'a contract address is 32 bytes' });
        }
      } catch (e) {
        ctx.addIssue({ code: 'custom', path, message: `not an address of this chain: ${(e as Error).message}` });
      }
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
/**
 * The network's manifest from `dir`, or the one bundled with the site when `dir` is null: a
 * serverless host ships only the site's own files.
 */
export async function loadDeployment(dir: string | null, network: string): Promise<Deployment> {
  if (!NETWORK_NAME.test(network)) throw new Error('network name is invalid');
  const file = dir === null ? 'the bundled deployment' : path.join(dir, `${network}.json`);
  const d = parseDeployment(dir === null ? JSON.stringify(bundled) : await readFile(file, 'utf8'));
  if (d.network !== network) throw new Error(`${file}: network is ${d.network}, expected ${network}`);
  return d;
}
