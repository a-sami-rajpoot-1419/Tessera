import 'server-only';
import { z } from 'zod';
import { indexFailure, query, sql, sqlState } from './db';
import { serverEnv } from './env';
import { ApiError } from './errors';
import { log } from './log';
import { headerByPendingId } from './network';

// The public forged-header demonstration. A visitor who passes Turnstile queues a request in
// Postgres (0008_attack_demo.sql); the attacker's own service picks it up, with its own key and
// bond, and the network's watchers are left to catch it. This server never talks to that
// service and holds no key.

const SITEVERIFY_URL = 'https://challenges.cloudflare.com/turnstile/v0/siteverify';
const SITEVERIFY_TIMEOUT_MS = 5_000;

/** Names what a token was solved for, so one from another form is refused. */
export const TURNSTILE_ACTION = 'forge-header';

type StateRow = {
  online: boolean;
  ready: boolean;
  evm_address: string | null;
  next_at: Date | null;
  cooldown_seconds: number;
  per_day: number;
  requested_at: Date | null;
  stage: 'queued' | 'forging' | 'submitted' | 'failed' | null;
  pending_id: string | null;
  height: string | null;
  tx: string | null;
};

export async function attackState() {
  const { turnstile } = serverEnv();
  if (!turnstile) return { enabled: false as const };
  const [s] = await query<StateRow>((db) => db`select * from tessera_web_api.attack_state()`);
  return {
    enabled: true as const,
    siteKey: turnstile.siteKey,
    /** The attacker's service reported within the last minute. */
    online: s.online,
    /** It holds an unlocked bond to lose. */
    funded: s.ready,
    attacker: s.evm_address,
    nextAt: s.next_at?.toISOString() ?? null,
    cooldownSeconds: s.cooldown_seconds,
    perDay: s.per_day,
    latest:
      s.stage === null || s.requested_at === null
        ? null
        : {
            requestedAt: s.requested_at.toISOString(),
            stage: s.stage,
            height: s.height === null ? null : Number(s.height),
            tx: s.tx,
            header: s.pending_id === null ? null : await headerByPendingId(s.pending_id),
          },
  };
}

const siteverify = z.object({
  success: z.boolean(),
  action: z.string().optional(),
  hostname: z.string().optional(),
  'error-codes': z.array(z.string()).optional(),
});

// Cloudflare's codes for a problem on this server's side, not the visitor's.
const OUR_FAULT = new Set(['missing-input-secret', 'invalid-input-secret', 'bad-request']);

/** The hosts this site is served at, or none when its address is not set (a devnet). */
function ownHosts(): string[] {
  const { siteUrl, hosts } = serverEnv();
  if (!siteUrl) return [];
  return [new URL(siteUrl).host, hosts.network, hosts.tusdc].flatMap((h) => (h ? [h.replace(/:\d+$/, '')] : []));
}

/**
 * Checks a Turnstile token with Cloudflare; throws unless a person solved it for this action,
 * on one of `hosts` when any are given.
 */
export async function checkHuman(token: string, secret: string, hosts: string[], fetcher: typeof fetch = fetch): Promise<void> {
  let answer: z.infer<typeof siteverify>;
  try {
    const res = await fetcher(SITEVERIFY_URL, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ secret, response: token }),
      signal: AbortSignal.timeout(SITEVERIFY_TIMEOUT_MS),
    });
    answer = siteverify.parse(await res.json());
  } catch (err) {
    log.error('turnstile did not answer', err);
    throw new ApiError('UPSTREAM_TIMEOUT', 'The human check is not answering. Try again in a moment.', 10);
  }
  const codes = answer['error-codes'] ?? [];
  if (codes.some((c) => OUR_FAULT.has(c))) {
    log.error('turnstile refused this server', new Error(codes.join(', ')));
    throw new ApiError('DEMO_UNAVAILABLE', 'The human check is not set up correctly on this site.');
  }
  // Cloudflare's test keys return no action, and a hostname of their own; a real key always
  // returns the widget's.
  const elsewhere =
    answer.action !== undefined &&
    (answer.action !== TURNSTILE_ACTION || (hosts.length > 0 && !hosts.includes(answer.hostname ?? '')));
  if (!answer.success || elsewhere) {
    throw new ApiError('NOT_HUMAN', 'The human check did not pass. Try it again.');
  }
}

/** What the database's answer means to a visitor: nothing when the request was queued. */
export function attackRefusal(outcome: string, nextAt: Date | null, now = Date.now()): ApiError | null {
  switch (outcome) {
    case 'queued':
      return null;
    case 'cooldown': {
      const wait = nextAt ? Math.max(1, Math.ceil((nextAt.getTime() - now) / 1000)) : 60;
      return new ApiError('RATE_LIMITED', 'A header was forged recently. The next attack opens when the countdown ends.', wait);
    }
    case 'unfunded':
      return new ApiError('DEMO_UNAVAILABLE', 'The attacker has no bond left to lose. It needs more test ETH first.');
    case 'offline':
      return new ApiError('DEMO_UNAVAILABLE', 'The attacker’s service is not running right now.');
    default:
      throw new Error(`unknown attack outcome ${outcome}`);
  }
}

export async function requestAttack(token: string): Promise<void> {
  const { turnstile } = serverEnv();
  if (!turnstile) throw new ApiError('DEMO_UNAVAILABLE', 'The attack demonstration is not enabled on this site.');
  await checkHuman(token, turnstile.secret, ownHosts());
  let row: { outcome: string; next_at: Date | null };
  // Asked once: after a lost connection the request may already be queued.
  try {
    [row] = await sql()<(typeof row)[]>`select outcome, next_at from tessera_web_api.request_attack()`;
  } catch (err) {
    if (sqlState(err) !== undefined && !indexFailure(err)) throw err;
    throw new ApiError('INDEX_UNAVAILABLE', 'The queue is not answering right now.', 30);
  }
  const refusal = attackRefusal(row.outcome, row.next_at);
  if (refusal) throw refusal;
}
