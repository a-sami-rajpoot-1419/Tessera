import 'server-only';
import { ConfigError } from './env';
import { ApiError } from './errors';
import { log } from './log';

// Every /api route runs through route(): one request ID, one error envelope, no internal
// detail in a response. The ID comes from proxy.ts (x-request-id) so it matches the logs.

const REQUEST_ID = /^[A-Za-z0-9-]{8,64}$/;

export function requestId(req: Request): string {
  const id = req.headers.get('x-request-id');
  return id && REQUEST_ID.test(id) ? id : crypto.randomUUID();
}

/** How long a CDN may serve a GET response; the browser always revalidates. */
export type Cache = { sMaxAge: number; swr: number } | 'no-store';

export const CACHE = {
  live: { sMaxAge: 5, swr: 25 }, // heads, pending headers, transfer stages
  slow: { sMaxAge: 30, swr: 120 }, // parameters, relayer lists
  static: { sMaxAge: 300, swr: 3600 }, // the deployment manifest
} as const;

function cacheHeader(c: Cache): string {
  return c === 'no-store' ? 'no-store' : `public, max-age=0, s-maxage=${c.sMaxAge}, stale-while-revalidate=${c.swr}`;
}

export function json(body: unknown, init: { status?: number; ref: string; cache?: Cache; headers?: Record<string, string> }) {
  return new Response(JSON.stringify(body, (_k, v) => (typeof v === 'bigint' ? v.toString() : v)), {
    status: init.status ?? 200,
    headers: {
      'content-type': 'application/json; charset=utf-8',
      'cache-control': cacheHeader(init.cache ?? 'no-store'),
      'x-request-id': init.ref,
      ...init.headers,
    },
  });
}

export function errorResponse(err: unknown, ref: string, route: string): Response {
  let e: ApiError;
  if (err instanceof ApiError) {
    e = err;
    if (e.status >= 500) log.warn('request failed', { ref, route, code: e.code });
  } else if (err instanceof ConfigError) {
    log.error('server is misconfigured', err, { ref, route, problems: err.problems });
    e = new ApiError('NOT_CONFIGURED', 'This deployment is not configured yet.');
  } else {
    log.error('unhandled error', err, { ref, route });
    e = new ApiError('INTERNAL', 'Something went wrong on our side.');
  }
  const headers: Record<string, string> = {};
  if (e.retryAfter !== undefined) headers['retry-after'] = String(e.retryAfter);
  return json(e.body(ref), { status: e.status, ref, headers });
}

type Handler<C> = (req: Request, ctx: C, ref: string) => Promise<Response>;

/** Wraps a route handler with request IDs and the error envelope. */
export function route<C>(name: string, handler: Handler<C>) {
  return async (req: Request, ctx: C): Promise<Response> => {
    const ref = requestId(req);
    try {
      return await handler(req, ctx, ref);
    } catch (err) {
      return errorResponse(err, ref, name);
    }
  };
}

/** Reads a JSON body of at most maxBytes, refusing other content types. */
export async function readJson(req: Request, maxBytes: number): Promise<unknown> {
  const type = req.headers.get('content-type') ?? '';
  if (!/^application\/json(\s*;|$)/i.test(type)) {
    throw new ApiError('UNSUPPORTED_MEDIA_TYPE', 'Send the body as application/json.');
  }
  const declared = Number(req.headers.get('content-length') ?? '0');
  if (declared > maxBytes) throw new ApiError('PAYLOAD_TOO_LARGE', `The body is larger than ${maxBytes} bytes.`);
  if (!req.body) throw new ApiError('BAD_REQUEST', 'The body is empty.');
  const reader = req.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    size += value.byteLength;
    if (size > maxBytes) {
      await reader.cancel();
      throw new ApiError('PAYLOAD_TOO_LARGE', `The body is larger than ${maxBytes} bytes.`);
    }
    chunks.push(value);
  }
  try {
    return JSON.parse(Buffer.concat(chunks).toString('utf8'));
  } catch {
    throw new ApiError('BAD_REQUEST', 'The body is not valid JSON.');
  }
}

/** Parses a ?limit= value within [1, max]. */
export function limitParam(url: URL, fallback: number, max: number): number {
  const raw = url.searchParams.get('limit');
  if (raw === null) return fallback;
  const n = Number(raw);
  if (!Number.isInteger(n) || n < 1 || n > max) throw new ApiError('BAD_REQUEST', `limit must be a whole number from 1 to ${max}.`);
  return n;
}
