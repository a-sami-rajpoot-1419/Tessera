# HTTP API

The website serves a read API under `/api/v1`. It is what the site itself uses. Nothing in it is part of the bridge's security: contracts check every proof, whatever the API says.

## Conventions

- Responses are JSON. Token and ETH amounts are strings in base units.
- List routes accept `limit`. Headers, slashes and a relayer's activity also accept `offset`, and say in `hasMore` whether older rows follow.
- Every response has an `x-request-id` header. Errors repeat it as `ref`:

  ```json
  { "error": { "code": "NOT_FOUND", "message": "…", "retryable": false, "ref": "…" } }
  ```

- Each client may make <!-- v:api_read_limit -->120<!-- /v --> read requests per calendar minute. Reports, transactions, delivery proofs and attack requests have lower limits. After that, requests return `429`.

## Routes

| Method and path | Returns |
|---|---|
| `GET /api/v1/health` | Whether the deployment file, index and chains are reachable. `503` if any is not. |
| `GET /api/v1/protocol/deployment` | Chain IDs and contract addresses |
| `GET /api/v1/network/overview` | Light-client state, protocol parameters and slashing totals |
| `GET /api/v1/network/relayers` | Bonded relayers that report to this site |
| `GET /api/v1/network/relayers/[address]` | One relayer's bond, report and activity |
| `GET /api/v1/network/headers` | Submitted Neutron headers. Filter with `status`. |
| `GET /api/v1/network/slashes` | Slashed bonds |
| `POST /api/v1/network/reports` | Accepts a relayer's signed report |
| `GET /api/v1/network/attack` | The forged-header demonstration: whether it can run now, and what became of the latest one |
| `POST /api/v1/network/attack` | Asks for a forged header. Needs a Turnstile `token`, and all visitors share one limit. |
| `GET /api/v1/tusdc/overview` | Supply on both chains, and transfer limits |
| `GET /api/v1/tusdc/transfers` | Transfers of one `account`, which is required |
| `GET /api/v1/tusdc/transfers/[id]` | One transfer and its stage |
| `GET /api/v1/tusdc/transfers/[id]/delivery` | The proof and call to deliver a Neutron → Sepolia transfer |
| `GET /api/v1/tusdc/sepolia/accounts/[address]` | Balance, allowance and faucet status |
| `GET /api/v1/tusdc/neutron/accounts/[address]` | Balances and signing details |
| `POST /api/v1/tusdc/neutron/simulate` | Simulates a signed burn |
| `POST /api/v1/tusdc/neutron/broadcast` | Broadcasts a signed burn |
| `GET /api/v1/tusdc/neutron/txs/[hash]` | Status of a burn |

The two Neutron `POST` routes accept only a tUSDC burn on this deployment, so they cannot be used as a general relay. The browser signs the transaction, and the site never sees a key.

## Finality

The index holds Sepolia only up to its last finalized block. The transfer and network routes add what happened since, read from Sepolia's newest blocks:

- `sent.final` and `executed.final` of a transfer are `false` while Ethereum has not finalized that transaction. A reorganization could still undo it. Headers, slashes and a relayer's activity carry the same mark as `final`.
- The network overview's header and slashing totals include these newest blocks.
- `sepoliaLive` is `false` when Sepolia could not be read. The answer then comes from the index alone and can trail the chain by the time finality takes.

The latency figures count finalized Sepolia blocks only.

## Errors

<!-- generated:api_errors -->
| Code | HTTP | Meaning |
|---|---|---|
| `BAD_REQUEST` | 400 | A parameter or the body is malformed |
| `INVALID_SIGNATURE` | 401 | A relayer report's signature does not verify |
| `NOT_BONDED` | 403 | The reporting relayer holds less than the minimum bond |
| `NOT_HUMAN` | 403 | The Turnstile check did not pass |
| `NOT_FOUND` | 404 | No such transfer, transaction or relayer |
| `STALE_REPORT` | 409 | The report is too old, or a newer one is stored |
| `PAYLOAD_TOO_LARGE` | 413 | The body is over the limit |
| `UNSUPPORTED_MEDIA_TYPE` | 415 | The body is not JSON |
| `TX_REJECTED` | 422 | Neutron refused the transaction |
| `RATE_LIMITED` | 429 | Too many requests; the `Retry-After` header says when to try again |
| `INTERNAL` | 500 | An unexpected failure. Quote the `ref` when reporting it. |
| `CHAIN_UNAVAILABLE` | 503 | A chain's RPC is not answering |
| `INDEX_UNAVAILABLE` | 503 | The database is not answering |
| `NOT_CONFIGURED` | 503 | The website is not configured for this deployment yet |
| `DEMO_UNAVAILABLE` | 503 | The attack demonstration is off, or its attacker cannot act now |
| `UPSTREAM_TIMEOUT` | 504 | A chain took too long to answer |
<!-- /generated:api_errors -->
