import 'server-only';
import { createHmac } from 'node:crypto';
import { isIPv6 } from 'node:net';
import { sql } from './db';
import { serverEnv, type ServerEnv } from './env';
import { log } from './log';

// A fixed-window limit per client and endpoint class, counted in Postgres
// (tessera_web_api.rate_limit_hit), so every server instance shares one count. The key is an
// HMAC of the class and the client address: no address is stored.

export const LIMITS = {
  read: { windowSeconds: 60, limit: 120 },
  report: { windowSeconds: 60, limit: 20 },
  // A Neutron simulation or broadcast relayed for a visitor's burn.
  tx: { windowSeconds: 60, limit: 20 },
  // Building a self-delivery proof: several Sepolia reads and a proven Neutron query.
  proof: { windowSeconds: 60, limit: 10 },
  // Asking for a forged header: each try costs a Turnstile check. Accepted requests are
  // limited for all visitors together by the database (0008_attack_demo.sql).
  attack: { windowSeconds: 3600, limit: 10 },
} as const;

export type LimitClass = keyof typeof LIMITS;

const TX_ROUTES = new Set(['/api/v1/tusdc/neutron/simulate', '/api/v1/tusdc/neutron/broadcast']);
const DELIVERY_ROUTE = /^\/api\/v1\/tusdc\/transfers\/[^/]+\/delivery$/;

/** The limit class of a request, by method and path. */
export function limitClass(method: string, path: string): LimitClass {
  if (method === 'POST' && path === '/api/v1/network/reports') return 'report';
  if (method === 'POST' && path === '/api/v1/network/attack') return 'attack';
  if (method === 'POST' && TX_ROUTES.has(path)) return 'tx';
  if (DELIVERY_ROUTE.test(path)) return 'proof';
  return 'read';
}

export type Verdict = { allowed: boolean; limit: number; remaining: number; resetAt: Date };

/**
 * What one client is counted as. An IPv6 customer is given at least a /64, 2^64 addresses to
 * pick from, so those count as one. An IPv4 address written as IPv6 counts as itself.
 */
export function clientNetwork(addr: string): string {
  if (!isIPv6(addr)) return addr;
  const full = new URL(`http://[${addr.split('%')[0]}]`).hostname.slice(1, -1);
  const [head, tail] = full.split('::');
  const left = head ? head.split(':') : [];
  const right = tail ? tail.split(':') : [];
  const groups = tail === undefined ? left : [...left, ...Array<string>(8 - left.length - right.length).fill('0'), ...right];
  if (groups.slice(0, 5).every((g) => g === '0') && groups[5] === 'ffff') {
    return groups.slice(6).flatMap((g) => [parseInt(g, 16) >> 8, parseInt(g, 16) & 255]).join('.');
  }
  return `${groups.slice(0, 4).join(':')}::/64`;
}

/** The client, from the one header the hosting proxy sets; '' when there is none. */
export function clientAddress(headers: Headers, env: Pick<ServerEnv, 'clientIpHeader'>): string {
  const h = env.clientIpHeader;
  if (h === 'none') return '';
  const v = headers.get(h)?.trim() ?? '';
  // A proxy appends the address it saw, so the last entry is the one no client can forge.
  return clientNetwork(h === 'x-forwarded-for' ? (v.split(',').pop()?.trim() ?? '') : v);
}

export function limitKey(secret: string, cls: LimitClass, addr: string): Buffer {
  return createHmac('sha256', secret).update(`${cls}\n${addr}`).digest();
}

/**
 * Counts one request. If the database cannot be reached the request is let through and
 * the failure logged: the limiter protects capacity, and the routes behind it still validate
 * everything themselves.
 */
export async function hit(cls: LimitClass, addr: string): Promise<Verdict | null> {
  const env = serverEnv();
  const { windowSeconds, limit } = LIMITS[cls];
  try {
    const [row] = await sql()<{ allowed: boolean; remaining: number; reset_at: Date }[]>`
      select allowed, remaining, reset_at
        from tessera_web_api.rate_limit_hit(${limitKey(env.rateLimitSecret, cls, addr)}, ${windowSeconds}, ${limit})`;
    return { allowed: row.allowed, limit, remaining: row.remaining, resetAt: row.reset_at };
  } catch (err) {
    log.error('rate limiter unavailable; request allowed', err, { cls });
    return null;
  }
}

export function limitHeaders(v: Verdict, now = Date.now()): Record<string, string> {
  const reset = Math.max(0, Math.ceil((v.resetAt.getTime() - now) / 1000));
  return {
    'ratelimit-limit': String(v.limit),
    'ratelimit-remaining': String(v.remaining),
    'ratelimit-reset': String(reset),
    ...(v.allowed ? {} : { 'retry-after': String(reset) }),
  };
}
