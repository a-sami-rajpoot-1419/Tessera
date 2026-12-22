import 'server-only';
import { createHmac } from 'node:crypto';
import { sql } from './db';
import { serverEnv, type ServerEnv } from './env';
import { log } from './log';

// A fixed-window limit per client and endpoint class, counted in Postgres
// (tessera_web_api.rate_limit_hit), so every server instance shares one count. The key is an
// HMAC of the class and the client address: no address is stored.

export const LIMITS = {
  read: { windowSeconds: 60, limit: 120 },
  report: { windowSeconds: 60, limit: 20 },
} as const;

export type LimitClass = keyof typeof LIMITS;

export type Verdict = { allowed: boolean; limit: number; remaining: number; resetAt: Date };

/** The client address, from the one header the hosting proxy sets; '' when there is none. */
export function clientAddress(headers: Headers, env: Pick<ServerEnv, 'clientIpHeader'>): string {
  const h = env.clientIpHeader;
  if (h === 'none') return '';
  const v = headers.get(h)?.trim() ?? '';
  // A proxy appends the address it saw, so the last entry is the one no client can forge.
  return h === 'x-forwarded-for' ? (v.split(',').pop()?.trim() ?? '') : v;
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
