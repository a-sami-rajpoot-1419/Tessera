import type { ErrorBody, ErrorCode } from '@/lib/server/errors';

// The browser's side of /api/v1: one GET helper that turns every failure into an
// ApiClientError with a sentence a visitor can act on. Retrying is the caller's choice
// (lib/client/live.ts), made from `retryable` and `retryAfter`.

/** A server type as it arrives over JSON: bigints and dates become strings. */
export type Json<T> = T extends bigint | Date
  ? string
  : T extends readonly (infer U)[]
    ? Json<U>[]
    : T extends object
      ? { [K in keyof T]: Json<T[K]> }
      : T;

export type ClientErrorCode = ErrorCode | 'NETWORK' | 'TIMEOUT' | 'BAD_RESPONSE';

export class ApiClientError extends Error {
  constructor(
    readonly code: ClientErrorCode,
    message: string,
    readonly retryable: boolean,
    readonly status?: number,
    readonly retryAfter?: number, // seconds
    readonly ref?: string,
  ) {
    super(message);
    this.name = 'ApiClientError';
  }
}

/** How long one request may take before it counts as failed. */
export const REQUEST_TIMEOUT_MS = 10_000;

function isErrorBody(v: unknown): v is ErrorBody {
  const e = (v as ErrorBody | null)?.error;
  return typeof e?.code === 'string' && typeof e.message === 'string' && typeof e.retryable === 'boolean';
}

/** Parses a failed response into an ApiClientError, whatever its body holds. */
export async function errorFromResponse(res: Response): Promise<ApiClientError> {
  const ref = res.headers.get('x-request-id') ?? undefined;
  let body: unknown = null;
  try {
    body = await res.json();
  } catch {
    // Not our envelope (a proxy's HTML page, an empty body): described from the status below.
  }
  if (isErrorBody(body)) {
    const e = body.error;
    return new ApiClientError(e.code, e.message, e.retryable, res.status, e.retryAfter, e.ref ?? ref);
  }
  const retryAfter = Number(res.headers.get('retry-after'));
  const transient = res.status === 408 || res.status === 429 || res.status >= 500;
  return new ApiClientError(
    'BAD_RESPONSE',
    transient ? 'The server is not answering properly right now.' : `The server refused the request (HTTP ${res.status}).`,
    transient,
    res.status,
    Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : undefined,
    ref,
  );
}

export async function apiGet<T>(path: string, signal?: AbortSignal): Promise<T> {
  const timeout = AbortSignal.timeout(REQUEST_TIMEOUT_MS);
  let res: Response;
  try {
    res = await fetch(path, {
      headers: { accept: 'application/json' },
      signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    });
  } catch (err) {
    if (signal?.aborted) throw err; // the caller cancelled: not a failure to report
    if (timeout.aborted) {
      throw new ApiClientError('TIMEOUT', 'The server took too long to answer.', true);
    }
    throw new ApiClientError('NETWORK', 'Could not reach the server. Check your connection.', true);
  }
  if (!res.ok) throw await errorFromResponse(res);
  try {
    return (await res.json()) as T;
  } catch {
    throw new ApiClientError('BAD_RESPONSE', 'The server sent an unreadable answer.', true, res.status);
  }
}

/** POSTs a JSON body; failures become ApiClientError as for apiGet. Never retried here. */
export async function apiPost<T>(path: string, body: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, {
      method: 'POST',
      headers: { accept: 'application/json', 'content-type': 'application/json' },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
    });
  } catch (err) {
    if ((err as Error)?.name === 'TimeoutError') {
      throw new ApiClientError('TIMEOUT', 'The server took too long to answer.', true);
    }
    throw new ApiClientError('NETWORK', 'Could not reach the server. Check your connection.', true);
  }
  if (!res.ok) throw await errorFromResponse(res);
  try {
    return (await res.json()) as T;
  } catch {
    throw new ApiClientError('BAD_RESPONSE', 'The server sent an unreadable answer.', true, res.status);
  }
}
