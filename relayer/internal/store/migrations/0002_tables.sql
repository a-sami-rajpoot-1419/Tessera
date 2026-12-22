-- Index tables. Everything here is derived from chain events and can be rebuilt by
-- re-indexing. Columns named *_block_time come from block headers and are the only
-- times used as protocol or latency data; observed_at, updated_at and last_seen_at are
-- the indexer's own clock.
--
-- The checks restate on-chain rules (SPEC section in each comment). A row that breaks one
-- means the indexer decoded something wrongly, so it is refused rather than stored.

-- A message as sent (SPEC §4). Executions are a separate table: the two events happen
-- on different chains and may be indexed in either order.
create table tessera.messages (
  id              tessera.hash32 primary key,
  src_chain       tessera.chain_name not null,
  dst_chain       tessera.chain_name not null,
  src_app         tessera.hash32 not null,
  dst_app         tessera.hash32 not null,
  nonce           tessera.uint64 not null,
  payload         bytea not null,
  -- Decoded tUSDC payload (SPEC §8.2) and the account that started the transfer.
  sender          tessera.account,
  recipient       tessera.account,
  amount          tessera.uint256,
  fee             tessera.uint256,
  sent_tx         tessera.hash32 not null,
  sent_block      tessera.height not null,
  sent_block_time timestamptz not null,
  observed_at     timestamptz not null default now(),
  constraint messages_route check (dst_chain <> src_chain),
  constraint messages_payload_size check (octet_length(payload) <= 1024),
  constraint messages_transfer_decoded check ((amount is null) = (fee is null)
                                          and (amount is null) = (recipient is null)),
  -- SPEC §8.2: 0 < amount <= 2^128 - 1, fee <= amount / 100 (integer division).
  constraint messages_transfer_bounds check (amount > 0 and amount < 2::numeric ^ 128
                                         and fee <= trunc(amount / 100)),
  constraint messages_source_nonce unique (src_chain, src_app, nonce)
);
create index messages_sent_block_time on tessera.messages (sent_block_time desc);
create index messages_sender on tessera.messages (sender) where sender is not null;

create table tessera.message_executions (
  id              tessera.hash32 primary key,
  chain           tessera.chain_name not null,
  tx              tessera.hash32 not null,
  block           tessera.height not null,
  block_time      timestamptz not null,
  executor        tessera.account not null,
  observed_at     timestamptz not null default now()
);

-- Neutron headers submitted to the Sepolia TendermintLightClient (SPEC §6.2, §6.6).
create table tessera.tm_headers (
  pending_id           tessera.hash32 primary key,
  height               tessera.height not null,
  trusted_height       tessera.height not null,
  submitter            tessera.account not null,
  header_hash          tessera.hash32 not null,
  app_hash             tessera.hash32 not null,
  deadline             timestamptz not null,
  status               text not null default 'pending',
  challenger           tessera.account,
  challenged_index     integer,
  submitted_tx         tessera.hash32 not null,
  submitted_block      tessera.height not null,
  submitted_block_time timestamptz not null,
  resolved_tx          tessera.hash32,
  resolved_block       tessera.height,
  resolved_block_time  timestamptz,
  observed_at          timestamptz not null default now(),
  constraint tm_headers_heights check (trusted_height > 0 and height > trusted_height),
  constraint tm_headers_status check (status in ('pending', 'finalized', 'rejected', 'discarded', 'misbehaviour')),
  constraint tm_headers_resolution check ((status = 'pending') = (resolved_tx is null)
                                      and (resolved_tx is null) = (resolved_block is null)
                                      and (resolved_tx is null) = (resolved_block_time is null)),
  constraint tm_headers_challenge check ((status = 'rejected') = (challenger is not null)
                                     and (challenger is null) = (challenged_index is null)
                                     and challenged_index >= 0)
);
create index tm_headers_height on tessera.tm_headers (height desc);
create index tm_headers_pending on tessera.tm_headers (deadline) where status = 'pending';

-- Sync-committee updates applied on Neutron (SPEC §7.1: at least 342 of 512 signers).
create table tessera.eth_updates (
  tx              tessera.hash32 not null,
  event_index     integer not null,
  block           tessera.height not null,
  block_time      timestamptz not null,
  finalized_slot  tessera.height not null,
  participants    smallint not null,
  rotated         boolean not null,
  submitter       tessera.account not null,
  observed_at     timestamptz not null default now(),
  primary key (tx, event_index),
  constraint eth_updates_event_index check (event_index >= 0),
  constraint eth_updates_participation check (participants between 342 and 512)
);
create index eth_updates_slot on tessera.eth_updates (finalized_slot desc);

-- Execution headers proven on Neutron; their state roots verify Sepolia storage proofs.
create table tessera.eth_execution_headers (
  block_number      tessera.height primary key,
  state_root        tessera.hash32 not null,
  proven_tx         tessera.hash32 not null,
  proven_block      tessera.height not null,
  proven_block_time timestamptz not null,
  observed_at       timestamptz not null default now()
);

-- BondManager events on Sepolia (SPEC §9.3). Balances are read from the chain; this is history.
create table tessera.bond_events (
  tx              tessera.hash32 not null,
  log_index       integer not null,
  block           tessera.height not null,
  block_time      timestamptz not null,
  relayer         tessera.account not null,
  kind            text not null,
  amount          tessera.uint256 not null,
  challenger      tessera.account,
  burned          tessera.uint256,
  observed_at     timestamptz not null default now(),
  primary key (tx, log_index),
  constraint bond_events_log_index check (log_index >= 0),
  constraint bond_events_kind check (kind in ('deposited', 'withdrawal_requested',
    'withdrawal_cancelled', 'withdrawn', 'locked', 'unlocked', 'slashed')),
  constraint bond_events_slash check ((kind = 'slashed') = (challenger is not null)
                                  and (challenger is null) = (burned is null))
);
create index bond_events_relayer on tessera.bond_events (relayer, block desc);
create index bond_events_slashes on tessera.bond_events (block_time desc) where kind = 'slashed';

-- Relayer processes and their heartbeat.
create table tessera.relayers (
  operator        tessera.slug primary key,
  evm_address     tessera.account,
  neutron_address tessera.account,
  roles           text[] not null,
  version         text not null,
  started_at      timestamptz not null,
  last_seen_at    timestamptz not null,
  constraint relayers_evm_address check (octet_length(evm_address) = 20),
  constraint relayers_roles check (cardinality(roles) between 1 and 5
    and roles <@ array['header-relay', 'watcher', 'eth-updater', 'executor', 'indexer']),
  constraint relayers_version check (version ~ '^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$'),
  constraint relayers_times check (last_seen_at >= started_at)
);

-- Indexer progress: the last fully processed block per chain and stream.
create table tessera.cursors (
  chain           tessera.chain_name not null,
  stream          tessera.slug not null,
  block           tessera.height not null,
  updated_at      timestamptz not null default now(),
  primary key (chain, stream)
);

-- Benchmark runs (Phase 8). Raw data stays in benchmarks/data; this indexes it.
create table tessera.benchmark_runs (
  id              uuid primary key default gen_random_uuid(),
  kind            tessera.slug not null,
  network         tessera.slug not null,
  commit_sha      text not null,
  started_at      timestamptz not null,
  finished_at     timestamptz,
  samples         integer,
  params          jsonb not null default '{}',
  results         jsonb,
  raw_path        text,
  constraint benchmark_runs_commit check (commit_sha ~ '^[0-9a-f]{40}$'),
  constraint benchmark_runs_times check (finished_at >= started_at),
  constraint benchmark_runs_samples check (samples >= 0),
  constraint benchmark_runs_params check (jsonb_typeof(params) = 'object' and pg_column_size(params) <= 65536),
  constraint benchmark_runs_results check (jsonb_typeof(results) = 'object' and pg_column_size(results) <= 1048576),
  constraint benchmark_runs_raw_path check (raw_path ~ '^benchmarks/data/[A-Za-z0-9._/-]{1,200}$'
                                        and raw_path !~ '\.\.')
);

alter table tessera.messages enable row level security;
alter table tessera.message_executions enable row level security;
alter table tessera.tm_headers enable row level security;
alter table tessera.eth_updates enable row level security;
alter table tessera.eth_execution_headers enable row level security;
alter table tessera.bond_events enable row level security;
alter table tessera.relayers enable row level security;
alter table tessera.cursors enable row level security;
alter table tessera.benchmark_runs enable row level security;
