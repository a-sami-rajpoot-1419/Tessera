// The error envelope every /api route returns, and the codes the UI maps to messages.
// Kept free of server-only imports so the client can share the types.

export const ERROR_CODES = {
  BAD_REQUEST: 400,
  INVALID_SIGNATURE: 401,
  NOT_BONDED: 403,
  NOT_HUMAN: 403,
  NOT_FOUND: 404,
  PAYLOAD_TOO_LARGE: 413,
  UNSUPPORTED_MEDIA_TYPE: 415,
  STALE_REPORT: 409,
  TX_REJECTED: 422,
  RATE_LIMITED: 429,
  INTERNAL: 500,
  CHAIN_UNAVAILABLE: 503,
  INDEX_UNAVAILABLE: 503,
  NOT_CONFIGURED: 503,
  DEMO_UNAVAILABLE: 503,
  UPSTREAM_TIMEOUT: 504,
} as const;

export type ErrorCode = keyof typeof ERROR_CODES;

export type ErrorBody = {
  error: {
    code: ErrorCode;
    message: string;
    retryable: boolean;
    retryAfter?: number; // seconds
    ref: string; // request ID, also in the x-request-id header and server logs
  };
};

const RETRYABLE: ReadonlySet<ErrorCode> = new Set([
  'RATE_LIMITED',
  'INTERNAL',
  'CHAIN_UNAVAILABLE',
  'INDEX_UNAVAILABLE',
  'UPSTREAM_TIMEOUT',
]);

/** An error meant for the client: its message is written for a visitor and is safe to show. */
export class ApiError extends Error {
  constructor(
    readonly code: ErrorCode,
    message: string,
    readonly retryAfter?: number,
  ) {
    super(message);
    this.name = 'ApiError';
  }

  get status(): number {
    return ERROR_CODES[this.code];
  }

  get retryable(): boolean {
    return RETRYABLE.has(this.code);
  }

  body(ref: string): ErrorBody {
    return {
      error: {
        code: this.code,
        message: this.message,
        retryable: this.retryable,
        ...(this.retryAfter !== undefined ? { retryAfter: this.retryAfter } : {}),
        ref,
      },
    };
  }
}

// Contract errors (custom error names from contracts-evm/src, and OpenZeppelin's
// EnforcedPause) in words a visitor can act on. Unknown names get a generic line.
const REVERTS: Record<string, string> = {
  AlreadyExecuted: 'This transfer has already been delivered.',
  NotFinalized: 'The header this proof needs is still in its challenge window.',
  ClientFrozen: 'The Tendermint light client is frozen, so delivery is paused until its owner recovers it.',
  TrustedStateExpired: 'The light client’s trusted state is too old to build on.',
  RootMismatch: 'The proof does not match the committed state root.',
  KeyMismatch: 'The proof is for a different storage key.',
  ValueMismatch: 'The proof shows a different value than the message.',
  StoreKeyMismatch: 'The proof is for a different store.',
  UnknownSource: 'The message comes from an app this bridge does not accept.',
  WrongDestination: 'The message is addressed to another chain or app.',
  RateLimited: 'The bridge’s hourly limit is used up. Try again once it refills.',
  FeeTooHigh: 'The fee is above the maximum the bridge allows.',
  ZeroAmount: 'Enter an amount above zero.',
  BadRecipient: 'The recipient address is not valid.',
  ClaimTooSoon: 'This address already claimed from the faucet recently.',
  InsufficientAvailable: 'Not enough unlocked bond for this.',
  WithdrawalNotReady: 'The bond withdrawal delay has not passed yet.',
  NothingToWithdraw: 'There is no requested withdrawal to complete.',
  ChallengeWindowOpen: 'The header’s challenge window has not closed yet.',
  ChallengeWindowClosed: 'The header’s challenge window has closed.',
  SignatureValid: 'The challenged signature is valid, so the challenge was refused.',
  EnforcedPause: 'The bridge is paused by its guardian.',
};

export function revertMessage(name: string | undefined): string {
  return (name && REVERTS[name]) || 'The contract refused the transaction.';
}
