import 'server-only';
import postgres from 'postgres';
import { ApiError } from './errors';
import { serverEnv } from './env';
import { log } from './log';
import { POLICIES, RetryExhaustedError, withRetry, type Classified } from './retry';

// The index database, reached as tessera_web (migration 0005_web.sql): SELECT on the public
// views and EXECUTE on tessera_web_api, nothing else. Every query is parameterised.

let client: postgres.Sql | undefined;

export function sql(): postgres.Sql {
  client ??= postgres(serverEnv().databaseUrl, {
    max: 5,
    idle_timeout: 20,
    connect_timeout: 5,
    // A pooler can keep a connection open and lose the reply, and Supavisor before 2.10 does
    // so for pipelined queries. One query at a time per connection avoids that; the limits
    // end any query left without an answer, also those not made through query() below, and
    // close its connection.
    max_pipeline: 1,
    query_timeout: POLICIES.index.timeoutMs / 1000,
    cancel_timeout: 2,
    // Supabase's transaction pooler cannot keep prepared statements across transactions.
    prepare: false,
    connection: { application_name: 'tessera-web' },
    onnotice: () => {},
  });
  return client;
}

// Connection loss, pooler pressure and cancelled or conflicting statements are transient;
// a constraint or permission error will fail the same way again.
const TRANSIENT_SQLSTATE = /^(08|53|57P0|40001|40P01|57014)/;
const TRANSIENT_CLIENT = new Set([
  'CONNECT_TIMEOUT',
  'CONNECTION_CLOSED',
  'CONNECTION_ENDED',
  'CONNECTION_DESTROYED',
  'QUERY_TIMEOUT',
  'ECONNREFUSED',
  'ECONNRESET',
  'ETIMEDOUT',
  'EPIPE',
  'ENOTFOUND',
  'EAI_AGAIN',
]);

export function classifyDbError(err: unknown): Classified {
  const code = (err as { code?: unknown })?.code;
  if (typeof code !== 'string') return { retry: false };
  return { retry: TRANSIENT_CLIENT.has(code) || TRANSIENT_SQLSTATE.test(code) };
}

/** SQLSTATE of a Postgres error, or undefined. */
export function sqlState(err: unknown): string | undefined {
  const code = (err as { code?: unknown })?.code;
  return typeof code === 'string' && /^[0-9A-Z]{5}$/.test(code) ? code : undefined;
}

// The index refused the connection itself (bad credentials, missing database or role): no
// retry helps, and for a visitor it is the same as the index being down.
const CONNECTION_REFUSED_SQLSTATE = /^(28|3D)/;

/** The API error for a failed index query, or null when the failure is a bug to surface. */
export function indexFailure(err: unknown): ApiError | null {
  const unavailable = () => new ApiError('INDEX_UNAVAILABLE', 'The activity index is not answering right now.', 10);
  if (err instanceof RetryExhaustedError) return unavailable();
  const state = sqlState(err);
  if (state && CONNECTION_REFUSED_SQLSTATE.test(state)) {
    log.error('index refused the connection', err, { sqlstate: state });
    return unavailable();
  }
  return null;
}

/**
 * Runs one query with the index retry policy. A timed-out attempt is cancelled on the server.
 * Exhausted retries and refused connections become INDEX_UNAVAILABLE; other errors pass
 * through to the caller.
 */
export async function query<T>(build: (db: postgres.Sql) => postgres.PendingQuery<postgres.Row[]>): Promise<T[]> {
  try {
    return await withRetry(
      async (signal) => {
        const q = build(sql());
        const cancel = () => void q.cancel();
        signal.addEventListener('abort', cancel, { once: true });
        try {
          return (await q) as unknown as T[];
        } finally {
          signal.removeEventListener('abort', cancel);
        }
      },
      POLICIES.index,
      classifyDbError,
    );
  } catch (err) {
    throw indexFailure(err) ?? err;
  }
}
