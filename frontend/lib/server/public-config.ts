import 'server-only';
import { headers } from 'next/headers';
import type { PublicConfig } from '@/lib/client/config';
import { deployment } from './deployment';
import { serverEnv } from './env';

// Block explorers of the public networks, by chain ID. A devnet has none, and the UI then
// shows hashes without links rather than links to the wrong chain.
const SEPOLIA_EXPLORERS: Record<number, string> = { 11155111: 'https://sepolia.etherscan.io' };
const NEUTRON_EXPLORERS: Record<string, string> = { 'pion-1': 'https://neutron.celat.one/pion-1' };

/** Link prefixes for a request to `host` (see PublicConfig.links). */
export function linkPrefixes(
  host: string | null,
  hosts: { network?: string; tusdc?: string },
  scheme: 'http' | 'https',
): PublicConfig['links'] {
  const here = host?.toLowerCase() ?? '';
  const prefix = (app: 'network' | 'tusdc') => {
    const own = hosts[app];
    if (own && here === own) return '';
    return own ? `${scheme}://${own}` : `/${app}`;
  };
  return { network: prefix('network'), tusdc: prefix('tusdc') };
}

export async function publicConfig(): Promise<PublicConfig> {
  const env = serverEnv();
  const dep = await deployment();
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
      explorer: NEUTRON_EXPLORERS[dep.neutron.chain_id] ?? null,
      contracts: { bridgeMint: dep.neutron.contracts.bridge_mint },
    },
    links: linkPrefixes(host, env.hosts, scheme),
    source: `deployments/${dep.network}.json`,
  };
}
