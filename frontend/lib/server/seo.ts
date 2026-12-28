import type { ServerEnv } from './env';

// Addresses that search engines, link previews and AI agents see. No 'server-only' import:
// proxy.ts uses this too, and it runs outside React.

/** The page's public address, set by proxy.ts on every page request. */
export const CANONICAL_HEADER = 'x-tessera-canonical';

type Site = Pick<ServerEnv, 'env' | 'siteUrl' | 'hosts'>;

/** The one public address of a page, given its path on the main host. Null without a site address. */
export function canonicalUrl({ env, siteUrl, hosts }: Site, path: string): string | null {
  if (!siteUrl) return null;
  for (const app of ['network', 'tusdc'] as const) {
    const host = hosts[app];
    if (host && (path === `/${app}` || path.startsWith(`/${app}/`))) {
      return `${env === 'testnet' ? 'https' : 'http'}://${host}${path.slice(app.length + 1)}`;
    }
  }
  return `${siteUrl}${path === '/' ? '' : path}`;
}

/** Only a public deployment belongs in a search index. */
export const indexable = ({ env, siteUrl }: Site): boolean => env === 'testnet' && siteUrl !== null;

/**
 * Google Search Console's proof of who owns one site address. The token is public, but it is
 * served from that address only: on another deployment it would name the wrong owner.
 */
const SEARCH_CONSOLE = {
  siteUrl: 'https://tessera-bridge.vercel.app',
  token: 'EoBXrDTdG2cr69cUg_124owimEBV-JwrDUILEwLPjvk', // gitleaks:allow -- public by design: it is in every page's source
};

export const googleVerification = ({ siteUrl }: Pick<ServerEnv, 'siteUrl'>): string | undefined =>
  siteUrl === SEARCH_CONSOLE.siteUrl ? SEARCH_CONSOLE.token : undefined;

/** Pages worth finding. Single transfers and relayers are left out; their pages say noindex. */
export const SITE_PATHS = [
  '/', '/about', '/benchmark',
  '/network', '/network/relayers', '/network/headers', '/network/bonds', '/network/attack', '/network/onboard',
  '/tusdc', '/tusdc/faucet',
];

/**
 * Search and AI crawlers, by the names their operators publish. All are welcome under the
 * same rules as everyone else. They are listed because a crawler looks for its own name first.
 */
export const CRAWLERS = [
  'Googlebot', 'Bingbot', 'DuckDuckBot', 'Applebot',
  'GPTBot', 'OAI-SearchBot', 'ChatGPT-User',
  'ClaudeBot', 'Claude-SearchBot', 'Claude-User',
  'PerplexityBot', 'Perplexity-User',
  'Google-Extended', 'Applebot-Extended', 'CCBot',
];
