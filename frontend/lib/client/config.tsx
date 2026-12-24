'use client';

import { createContext, useContext } from 'react';

// Deployment facts the browser needs, read by the server from the manifest and its
// environment at request time (lib/server/public-config.ts), never baked into the build.
// No RPC endpoint is here: wallet transactions go through the visitor's own wallet.

export type PublicConfig = {
  env: 'devnet' | 'testnet';
  network: string;
  sepolia: {
    chainId: number;
    explorer: string | null;
    contracts: { bondManager: `0x${string}`; tendermintLightClient: `0x${string}`; bridgeVault: `0x${string}`; tusdc: `0x${string}` };
  };
  /** The CosmWasm side: a Neutron chain or another that can host it (`name` says which). */
  neutron: {
    chainId: string;
    name: string;
    prefix: string;
    feeDenom: string;
    feeSymbol: string;
    feeDecimals: number;
    gasPrice: number;
    /** Public endpoints Keplr adds the chain with; this site never calls them. */
    rpc: string | null;
    rest: string | null;
    explorerTx: string | null;
    contracts: { bridgeMint: string };
  };
  /**
   * Prefix of each app's links as seen from the host serving this request: '' on the app's
   * own host, its origin from another host when it has one, else its path ('/network').
   */
  links: {
    network: string;
    tusdc: string;
    /** The main site (landing page, docs, benchmarks, about): '' unless an app's own host serves this. */
    site: string;
  };
  /** The public forged-header demonstration is set up on this site. */
  attackDemo: boolean;
  source: string;
};

const Ctx = createContext<PublicConfig | null>(null);

export function PublicConfigProvider({ value, children }: { value: PublicConfig; children: React.ReactNode }) {
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function usePublicConfig(): PublicConfig {
  const v = useContext(Ctx);
  if (!v) throw new Error('usePublicConfig outside PublicConfigProvider');
  return v;
}

/** The CosmWasm chain's name, as shown to people. */
export const useCosmosName = () => usePublicConfig().neutron.name;

/** A link into an app, right for the host serving this page. */
export function appHref(cfg: PublicConfig, app: 'network' | 'tusdc', path = ''): string {
  const prefix = cfg.links[app];
  return `${prefix}${path}` || '/';
}

export function sepoliaTxUrl(cfg: PublicConfig, tx: string): string | null {
  return cfg.sepolia.explorer ? `${cfg.sepolia.explorer}/tx/${tx}` : null;
}

export function sepoliaAddressUrl(cfg: PublicConfig, addr: string): string | null {
  return cfg.sepolia.explorer ? `${cfg.sepolia.explorer}/address/${addr}` : null;
}

export function neutronTxUrl(cfg: PublicConfig, tx: string): string | null {
  return cfg.neutron.explorerTx ? `${cfg.neutron.explorerTx}${tx.replace(/^0x/, '').toUpperCase()}` : null;
}

/** The path inside an app of a URL path, whether served at /<app>/… or on the app's own host. */
export function appPath(app: 'network' | 'tusdc', pathname: string): string {
  const prefix = `/${app}`;
  const p = pathname === prefix || pathname.startsWith(`${prefix}/`) ? pathname.slice(prefix.length) : pathname;
  return p === '/' ? '' : p.replace(/\/$/, '');
}

/** The console path of a URL path, whether served at /network/… or on its own host. */
export const consolePath = (pathname: string) => appPath('network', pathname);
