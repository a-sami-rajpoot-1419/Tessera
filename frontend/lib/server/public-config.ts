import 'server-only';
import { headers } from 'next/headers';
import type { PublicConfig } from '@/lib/client/config';
import { deployment } from './deployment';
import { serverEnv } from './env';

// Block explorers of the public EVM networks, by chain ID (the manifest names the other side's). A devnet has none, and the UI then
// shows hashes without links rather than links to the wrong chain.
const SEPOLIA_EXPLORERS: Record<number, string> = { 11155111: 'https://sepolia.etherscan.io' };

/** Link prefixes for a request to `host` (see PublicConfig.links). */
export function linkPrefixes(
  host: string | null,
  hosts: { network?: string; tusdc?: string },
  scheme: 'http' | 'https',
  siteUrl: string | null = null,
): PublicConfig['links'] {
  const here = host?.toLowerCase() ?? '';
  const prefix = (app: 'network' | 'tusdc') => {
    const own = hosts[app];
    if (own && here === own) return '';
    return own ? `${scheme}://${own}` : `/${app}`;
  };
  const onAppHost = here !== '' && (here === hosts.network || here === hosts.tusdc);
  return { network: prefix('network'), tusdc: prefix('tusdc'), site: onAppHost ? (siteUrl ?? '') : '' };
}

export async function publicConfig(): Promise<PublicConfig> {
  const env = serverEnv();
  const dep = await deployment();
  const { chain } = dep.neutron;
  const scheme = env.env === 'testnet' ? 'https' : 'http';
  const host = (await headers()).get('host');
  return {
    env: env.env,
    network: dep.network,
    sepolia: {
      chainId: dep.sepolia.chain_id,
      explorer: SEPOLIA_EXPLORERS[dep.sepolia.chain_id] ?? null,
      contracts: {
        bondManager: dep.sepolia.contracts.bond_manager,
        tendermintLightClient: dep.sepolia.contracts.tendermint_light_client,
        bridgeVault: dep.sepolia.contracts.bridge_vault,
        tusdc: dep.sepolia.contracts.tusdc,
      },
    },
    neutron: {
      chainId: dep.neutron.chain_id,
      name: chain.name,
      prefix: chain.bech32_prefix,
      feeDenom: chain.fee_denom,
      feeSymbol: chain.fee_symbol,
      feeDecimals: chain.fee_decimals,
      gasPrice: Number(chain.gas_price),
      rpc: chain.rpc ?? null,
      rest: chain.rest ?? null,
      explorerTx: chain.explorer_tx ?? null,
      contracts: { bridgeMint: dep.neutron.contracts.bridge_mint },
    },
    links: linkPrefixes(host, env.hosts, scheme, env.siteUrl),
    attackDemo: env.turnstile !== null,
    source: `deployments/${dep.network}.json`,
  };
}
