# Database

The indexer copies events from both chains into Postgres. The relayer uses it to find work, and the website uses it for lists and history. It is a convenience: losing or corrupting it can delay a message or show a wrong number, but it cannot move funds.

The schema is in [`relayer/internal/store/migrations`](../relayer/internal/store/migrations), and `tessera migrate` applies it.

## Tables

All tables are in the `tessera` schema.

| Table | Holds |
|---|---|
| `messages` | Messages sent from either chain |
| `message_executions` | Deliveries. Kept apart because the two chains are indexed in either order. |
| `tm_headers` | Neutron headers submitted to Sepolia, and how each ended |
| `tm_recoveries` | States the Neutron light client started from: at deployment, and at each recovery |
| `eth_updates` | Sync-committee updates applied on Neutron |
| `eth_execution_headers` | Ethereum execution blocks proven on Neutron |
| `bond_events` | Deposits, withdrawals and slashes |
| `relayers` | Heartbeats of the relayers that share this database |
| `relayer_reports` | Signed reports from relayers run by anyone |
| `cursors` | How far each chain has been indexed |
| `rate_limits` | Request counters for the website, under hashed keys |
| `attack_requests` | Forged headers visitors asked for, and what each led to |
| `attacker` | Whether the demonstration's attacker is running and holds a bond |
| `benchmark_runs` | Reserved for testnet measurements. The benchmark page does not read it. |

Views in the `public` schema expose this data for reading. The `messages` view works out each transfer's stage and duration. Headers dropped by a light-client recovery stay as history, and the `tm_headers` view marks them `superseded`; they never make a transfer deliverable.

## Rules

- **Writes go through functions.** The relayer and the website cannot write to a table directly.
- **Writing twice is safe.** Recording the same event again changes nothing. Recording different data under the same key is refused.
- **Chain time is separate from database time.** Columns ending in `_block_time` come from block headers, and only those are used to measure latency.
- **Only final blocks are indexed,** so a reorganization does not leave false records. For a transfer's current stage, the website adds Sepolia's newest events when it answers a request, and [marks them as not final](http-api.md#finality). They are never stored.
- **Applied migrations never change.** A checksum stops the run if one has been edited.

## Roles

| Role | Can do |
|---|---|
| Administrator | Apply migrations |
| `tessera_relayer` | Call the write functions of the relayer and of the demonstration's attacker |
| `tessera_web` | Read the public views, store verified reports, count requests and queue a forged header |

After each migration, an audit compares the actual permissions with this model and fails if anything extra is allowed.
