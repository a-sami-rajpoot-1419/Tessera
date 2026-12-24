import 'server-only';
import { z } from 'zod';

// The website server's configuration. Read once; a missing or malformed value stops the
// server at startup (instrumentation.ts) instead of failing on a visitor's request.
// Mirrors relayer/internal/config: devnet may use local plain-HTTP endpoints, a testnet may not.

const envName = z.enum(['devnet', 'testnet']);
export type EnvName = z.infer<typeof envName>;

const hostname = z
  .string()
  .regex(/^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[0-9]{1,5})?$/, 'must be a host name');

const isLocalHost = (host: string) =>
  host === 'localhost' || host.endsWith('.localhost') || host === '127.0.0.1' || host === '[::1]' || host === '0.0.0.0';

/** Validates a URL the way relayer/internal/config checkEndpoint does; never echoes it. */
export function checkEndpoint(env: EnvName, raw: string, schemes: string[]): string | null {
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return 'not a valid URL';
  }
  const scheme = u.protocol.replace(/:$/, '');
  if (!schemes.includes(scheme)) return `scheme must be one of ${schemes.join(', ')}`;
  if (env === 'devnet') return null;
  if (isLocalHost(u.hostname)) return `a ${env} deployment must not use a local endpoint`;
  if (scheme === 'http') return `a ${env} deployment must use https`;
  if (scheme === 'postgres' || scheme === 'postgresql') {
    const mode = u.searchParams.get('sslmode');
    if (mode !== 'require' && mode !== 'verify-ca' && mode !== 'verify-full') {
      return `a ${env} deployment must set sslmode=require or stricter`;
    }
  }
  return null;
}

const raw = z.object({
  TESSERA_ENV: envName,
  TESSERA_NETWORK: z.string().regex(/^[a-z0-9][a-z0-9-]{0,31}$/, 'must be a network name'),
  // Unset: the public deployment this site was built with (data/deployment.json).
  TESSERA_DEPLOYMENTS_DIR: z.string().min(1).optional(),
  SEPOLIA_RPC_URLS: z.string().min(1),
  NEUTRON_RPC_URLS: z.string().min(1),
  TESSERA_WEB_DATABASE_URL: z.string().min(1),
  TESSERA_RATE_LIMIT_SECRET: z.string().min(32, 'must be at least 32 characters'),
  // The request header the hosting proxy sets to the visitor's address. Anything else a
  // client can forge, so it is named explicitly rather than guessed.
  TESSERA_CLIENT_IP_HEADER: z.enum(['x-real-ip', 'cf-connecting-ip', 'x-forwarded-for', 'none']),
  // The site's public address, for canonical links, the sitemap and link previews.
  TESSERA_SITE_URL: z.string().min(1).optional(),
  TESSERA_NETWORK_HOST: hostname.optional(),
  TESSERA_TUSDC_HOST: hostname.optional(),
  // Cloudflare Turnstile: both turn the public forged-header demonstration on.
  TESSERA_TURNSTILE_SITE_KEY: z.string().min(1).optional(),
  TESSERA_TURNSTILE_SECRET: z.string().min(1).optional(),
});

export type ServerEnv = {
  env: EnvName;
  network: string;
  deploymentsDir: string | null;
  sepoliaRpcUrls: string[];
  neutronRpcUrls: string[];
  databaseUrl: string;
  rateLimitSecret: string;
  clientIpHeader: z.infer<typeof raw>['TESSERA_CLIENT_IP_HEADER'];
  /** The main host's origin, without a trailing slash. A testnet always has one. */
  siteUrl: string | null;
  hosts: { network?: string; tusdc?: string };
  turnstile: { siteKey: string; secret: string } | null;
};

export class ConfigError extends Error {
  constructor(readonly problems: string[]) {
    super(`server configuration is invalid:\n  ${problems.join('\n  ')}`);
    this.name = 'ConfigError';
  }
}

const MAX_ENDPOINTS = 5;

// Cloudflare's published test keys pass or fail every visitor alike.
const TURNSTILE_TEST_KEY = /^[123]x0{8}/;

function endpointList(env: EnvName, name: string, value: string, schemes: string[], problems: string[]) {
  const list = value.split(',').map((s) => s.trim()).filter(Boolean);
  if (list.length === 0 || list.length > MAX_ENDPOINTS) {
    problems.push(`${name}: give 1 to ${MAX_ENDPOINTS} comma-separated URLs`);
  }
  list.forEach((u, i) => {
    const p = checkEndpoint(env, u, schemes);
    if (p) problems.push(`${name}[${i}]: ${p}`);
  });
  return list;
}

function siteOrigin(env: EnvName, value: string, problems: string[]): string | null {
  const p = checkEndpoint(env, value, ['http', 'https']);
  if (p) {
    problems.push(`TESSERA_SITE_URL: ${p}`);
    return null;
  }
  const u = new URL(value);
  if (u.pathname !== '/' || u.search || u.hash || u.username || u.password) {
    problems.push('TESSERA_SITE_URL: give only the scheme and host, such as https://bridge.example');
    return null;
  }
  return u.origin;
}

/** Parses the environment; throws ConfigError naming every problem, never a value. */
export function parseServerEnv(source: Record<string, string | undefined>): ServerEnv {
  const blankToUndefined = Object.fromEntries(
    Object.entries(source).map(([k, v]) => [k, v === '' ? undefined : v]),
  );
  const r = raw.safeParse(blankToUndefined);
  if (!r.success) {
    throw new ConfigError(r.error.issues.map((i) => `${i.path.join('.')}: ${i.message}`));
  }
  const e = r.data;
  const problems: string[] = [];
  const sepolia = endpointList(e.TESSERA_ENV, 'SEPOLIA_RPC_URLS', e.SEPOLIA_RPC_URLS, ['http', 'https'], problems);
  const neutron = endpointList(e.TESSERA_ENV, 'NEUTRON_RPC_URLS', e.NEUTRON_RPC_URLS, ['http', 'https'], problems);
  const db = checkEndpoint(e.TESSERA_ENV, e.TESSERA_WEB_DATABASE_URL, ['postgres', 'postgresql']);
  if (db) problems.push(`TESSERA_WEB_DATABASE_URL: ${db}`);
  if (e.TESSERA_ENV !== 'devnet' && e.TESSERA_CLIENT_IP_HEADER === 'none') {
    problems.push('TESSERA_CLIENT_IP_HEADER: a testnet deployment must name the proxy header that carries the client address');
  }
  // Vercel names the project's production address itself, on previews too.
  const vercelHost = blankToUndefined.VERCEL_PROJECT_PRODUCTION_URL;
  const site = e.TESSERA_SITE_URL ?? (vercelHost && `https://${vercelHost}`);
  const siteUrl = site ? siteOrigin(e.TESSERA_ENV, site, problems) : null;
  if (e.TESSERA_ENV !== 'devnet' && !site) {
    problems.push('TESSERA_SITE_URL: a testnet deployment must name its public address');
  }
  const siteKey = e.TESSERA_TURNSTILE_SITE_KEY;
  const secret = e.TESSERA_TURNSTILE_SECRET;
  if (!siteKey !== !secret) {
    problems.push('TESSERA_TURNSTILE_SITE_KEY, TESSERA_TURNSTILE_SECRET: set both, or neither');
  }
  if (e.TESSERA_ENV !== 'devnet' && [siteKey, secret].some((k) => k && TURNSTILE_TEST_KEY.test(k))) {
    problems.push('TESSERA_TURNSTILE_*: a testnet deployment must not use Turnstile’s test keys');
  }
  if (problems.length) throw new ConfigError(problems);
  return {
    env: e.TESSERA_ENV,
    network: e.TESSERA_NETWORK,
    deploymentsDir: e.TESSERA_DEPLOYMENTS_DIR ?? null,
    sepoliaRpcUrls: sepolia,
    neutronRpcUrls: neutron,
    databaseUrl: e.TESSERA_WEB_DATABASE_URL,
    rateLimitSecret: e.TESSERA_RATE_LIMIT_SECRET,
    clientIpHeader: e.TESSERA_CLIENT_IP_HEADER,
    siteUrl,
    hosts: { network: e.TESSERA_NETWORK_HOST, tusdc: e.TESSERA_TUSDC_HOST },
    turnstile: siteKey && secret ? { siteKey, secret } : null,
  };
}

let cached: ServerEnv | undefined;

/** The process's configuration, parsed on first use. */
export function serverEnv(): ServerEnv {
  cached ??= parseServerEnv(process.env);
  return cached;
}
