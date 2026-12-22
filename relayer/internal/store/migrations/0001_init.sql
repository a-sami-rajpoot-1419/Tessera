-- Tessera v2 schema. Applied by `tessera migrate` with the admin connection.
--
-- Everything here is derived from chain events and can be rebuilt by re-indexing.
-- Times named *_block_time come from block headers; observed_at / updated_at are
-- the indexer's own clock and are never used as protocol or latency data.
--
-- Access:
--   tessera_relayer  writes (least privilege, no DDL); created NOLOGIN here, the
--                    operator sets its password once (docs/runbook).
--   anon, authenticated (website) read the public tables through row-level security.

do $$
begin
  if not exists (select 1 from pg_roles where rolname = 'tessera_relayer') then
    create role tessera_relayer nologin noinherit;
  end if;
end
$$;

create domain chain_name as text check (value in ('sepolia', 'neutron'));
create domain hash32 as bytea check (octet_length(value) = 32);
create domain uint256 as numeric(78, 0) check (value >= 0 and value < 2::numeric ^ 256);
create domain uint64 as numeric(20, 0) check (value >= 0 and value < 2::numeric ^ 64);

-- Cross-chain messages (SPEC §4). One row per message ID, filled in as its stages appear on chain.
create table messages (
  id                  hash32 primary key,
  src_chain           chain_name not null,
  dst_chain           chain_name not null check (dst_chain <> src_chain),
  src_app             hash32 not null,
  dst_app             hash32 not null,
  nonce               uint64 not null,
  payload             bytea not null check (octet_length(payload) <= 1024),
  -- tUSDC payload (SPEC §8.2), decoded by the indexer; null for other apps.
  sender              text,
  recipient           text,
  amount              uint256,
  fee                 uint256,
  sent_tx             text not null,
  sent_block          bigint not null check (sent_block >= 0),
  sent_block_time     timestamptz not null,
  executed_tx         text,
  executed_block      bigint check (executed_block >= 0),
  executed_block_time timestamptz,
  executor            text,
  observed_at         timestamptz not null default now(),
  unique (src_chain, src_app, nonce),
  check ((executed_tx is null) = (executed_block is null)
     and (executed_tx is null) = (executed_block_time is null)
     and (executed_tx is null) = (executor is null))
);
create index messages_sent_block_time on messages (sent_block_time desc);
create index messages_pending on messages (src_chain, sent_block) where executed_tx is null;

-- Neutron headers submitted to the Sepolia TendermintLightClient (SPEC §6).
create table tm_headers (
  pending_id          hash32 primary key,
  height              bigint not null check (height > 0),
  trusted_height      bigint not null check (trusted_height > 0),
  submitter           text not null,
  header_hash         hash32 not null,
  app_hash            hash32 not null,
  deadline            timestamptz not null,
  status              text not null default 'pending'
                      check (status in ('pending', 'finalized', 'rejected', 'discarded', 'misbehaviour')),
  challenger          text,
  challenged_index    integer check (challenged_index >= 0),
  submitted_tx        text not null,
  submitted_block     bigint not null,
  submitted_block_time timestamptz not null,
  resolved_tx         text,
  resolved_block      bigint,
  resolved_block_time timestamptz,
  observed_at         timestamptz not null default now(),
  check ((status = 'pending') = (resolved_tx is null)),
  check ((status = 'rejected') = (challenger is not null))
);
create index tm_headers_height on tm_headers (height desc);
create index tm_headers_pending on tm_headers (deadline) where status = 'pending';

-- Sync-committee updates applied to the Neutron eth-light-client (SPEC §7.1).
create table eth_updates (
  tx_hash             text not null,
  event_index         integer not null check (event_index >= 0),
  block               bigint not null,
  block_time          timestamptz not null,
  finalized_slot      bigint not null check (finalized_slot >= 0),
  participants        smallint not null check (participants between 0 and 512),
  rotated             boolean not null,
  submitter           text not null,
  observed_at         timestamptz not null default now(),
  primary key (tx_hash, event_index)
);
create index eth_updates_slot on eth_updates (finalized_slot desc);

-- Execution headers proven on Neutron: their state roots can verify Sepolia storage proofs.
create table eth_execution_headers (
  block_number        bigint primary key check (block_number >= 0),
  state_root          hash32 not null,
  proven_tx           text not null,
  proven_block        bigint not null,
  proven_block_time   timestamptz not null,
  observed_at         timestamptz not null default now()
);

-- BondManager events on Sepolia (SPEC §9.3). Balances are read from the chain; this is history.
create table bond_events (
  tx_hash             text not null,
  log_index           integer not null check (log_index >= 0),
  block               bigint not null,
  block_time          timestamptz not null,
  relayer             text not null,
  kind                text not null check (kind in ('deposited', 'withdrawal_requested',
                      'withdrawal_cancelled', 'withdrawn', 'locked', 'unlocked', 'slashed')),
  amount              uint256 not null,
  challenger          text,
  burned              uint256,
  observed_at         timestamptz not null default now(),
  primary key (tx_hash, log_index),
  check ((kind = 'slashed') = (challenger is not null and burned is not null))
);
create index bond_events_relayer on bond_events (relayer, block desc);
create index bond_events_slashes on bond_events (block_time desc) where kind = 'slashed';

-- Relayer processes and their heartbeat (observed times, by definition).
create table relayers (
  operator            text primary key check (operator ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
  evm_address         text,
  neutron_address     text,
  roles               text[] not null,
  version             text not null,
  started_at          timestamptz not null,
  last_seen_at        timestamptz not null
);

-- Indexer progress: the last fully processed block per chain and stream.
create table cursors (
  chain               chain_name not null,
  stream              text not null,
  block               bigint not null check (block >= 0),
  updated_at          timestamptz not null default now(),
  primary key (chain, stream)
);

-- Benchmark runs (Phase 8): raw data stays in benchmarks/data; this indexes it.
create table benchmark_runs (
  id                  uuid primary key default gen_random_uuid(),
  kind                text not null,
  network             text not null,
  commit_sha          text not null check (commit_sha ~ '^[0-9a-f]{40}$'),
  started_at          timestamptz not null,
  finished_at         timestamptz,
  samples             integer check (samples >= 0),
  params              jsonb not null default '{}',
  results             jsonb,
  raw_path            text
);

-- Stage of each message, from chain data only (SPEC §6.7, §7.2):
--   executed; provable (a finalized header or proven execution block covers it); sent.
create view message_status with (security_invoker = true) as
select m.*,
  case
    when m.executed_tx is not null then 'executed'
    when m.src_chain = 'neutron' and exists (
      select 1 from tm_headers h where h.status = 'finalized' and h.height > m.sent_block) then 'provable'
    when m.src_chain = 'sepolia' and exists (
      select 1 from eth_execution_headers e where e.block_number >= m.sent_block) then 'provable'
    else 'sent'
  end as stage,
  extract(epoch from (m.executed_block_time - m.sent_block_time)) as latency_seconds
from messages m;

-- ── Privileges ───────────────────────────────────────────────────────────────
-- Start from nothing on this schema's tables, then grant what each role needs.
revoke all on messages, tm_headers, eth_updates, eth_execution_headers, bond_events,
  relayers, cursors, benchmark_runs, message_status from public;
do $$
begin
  if exists (select 1 from pg_roles where rolname = 'anon') then
    execute 'revoke all on messages, tm_headers, eth_updates, eth_execution_headers, bond_events,
      relayers, cursors, benchmark_runs, message_status from anon, authenticated';
    execute 'grant select on messages, tm_headers, eth_updates, eth_execution_headers, bond_events,
      relayers, benchmark_runs, message_status to anon, authenticated';
  end if;
end
$$;

grant usage on schema public to tessera_relayer;
grant select, insert, update on messages, tm_headers, eth_updates, eth_execution_headers,
  bond_events, relayers, cursors, benchmark_runs to tessera_relayer;
grant select on message_status to tessera_relayer;

alter table messages enable row level security;
alter table tm_headers enable row level security;
alter table eth_updates enable row level security;
alter table eth_execution_headers enable row level security;
alter table bond_events enable row level security;
alter table relayers enable row level security;
alter table cursors enable row level security;
alter table benchmark_runs enable row level security;

do $$
declare t text;
begin
  foreach t in array array['messages', 'tm_headers', 'eth_updates', 'eth_execution_headers',
                           'bond_events', 'relayers', 'cursors', 'benchmark_runs'] loop
    execute format('create policy relayer_all on %I to tessera_relayer using (true) with check (true)', t);
    if t <> 'cursors' and exists (select 1 from pg_roles where rolname = 'anon') then
      execute format('create policy public_read on %I for select to anon, authenticated using (true)', t);
    end if;
  end loop;
end
$$;
