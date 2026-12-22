-- The relayer's API: the only way to write to the index, and the reads its roles need.
--
-- Every function is SECURITY DEFINER, owned by tessera_writer (via tessera_admin.seal_api),
-- runs with an empty search_path and names every object by schema, and uses no dynamic SQL.
-- Arguments are plain types; each value is checked by its column's domain or by the
-- checks below before anything is stored.
--
-- Recording is idempotent: the same event recorded twice returns false and changes nothing.
-- The same key with different data is refused, because one of the two reads is wrong.
--
-- Error codes (SQLSTATE class TS, mapped in store/errors.go):
--   TS001  conflict: this key is already recorded with different data
--   TS002  invalid transition (unknown header, or one already resolved differently)
--   TS003  the cursor would move backwards
--   TS004  invalid argument

-- Block times come from block headers: refuse ones before Ethereum's genesis or in the future.
create function tessera.check_block_time(t timestamptz)
returns void
language plpgsql
stable
set search_path = ''
as $$
begin
  if t is null or t < '2015-07-30T00:00:00Z' or t > pg_catalog.now() + interval '5 minutes' then
    raise exception 'block time % is out of range', t using errcode = 'TS004';
  end if;
end
$$;

create function tessera_api.record_message_sent(
  p_id bytea, p_src_chain text, p_dst_chain text, p_src_app bytea, p_dst_app bytea,
  p_nonce numeric, p_payload bytea, p_sender bytea, p_recipient bytea,
  p_amount numeric, p_fee numeric, p_tx bytea, p_block bigint, p_block_time timestamptz)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  old tessera.messages;
begin
  perform tessera.check_block_time(p_block_time);
  insert into tessera.messages (id, src_chain, dst_chain, src_app, dst_app, nonce, payload,
    sender, recipient, amount, fee, sent_tx, sent_block, sent_block_time)
  values (p_id, p_src_chain, p_dst_chain, p_src_app, p_dst_app, p_nonce, p_payload,
    p_sender, p_recipient, p_amount, p_fee, p_tx, p_block, p_block_time)
  on conflict (id) do nothing;
  if found then
    return true;
  end if;
  select * into old from tessera.messages where id = p_id;
  if (old.src_chain::text, old.dst_chain::text, old.src_app::bytea, old.dst_app::bytea,
      old.nonce::numeric, old.payload, old.sender::bytea, old.recipient::bytea,
      old.amount::numeric, old.fee::numeric, old.sent_tx::bytea, old.sent_block::bigint,
      old.sent_block_time)
     is distinct from
     (p_src_chain, p_dst_chain, p_src_app, p_dst_app, p_nonce, p_payload, p_sender,
      p_recipient, p_amount, p_fee, p_tx, p_block, p_block_time) then
    raise exception 'message % is already recorded with different data',
      pg_catalog.encode(p_id, 'hex') using errcode = 'TS001';
  end if;
  return false;
end
$$;

create function tessera_api.record_message_executed(
  p_id bytea, p_chain text, p_tx bytea, p_block bigint, p_block_time timestamptz, p_executor bytea)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  old tessera.message_executions;
  dst text;
begin
  perform tessera.check_block_time(p_block_time);
  select m.dst_chain into dst from tessera.messages m where m.id = p_id;
  if dst is not null and dst <> p_chain then
    raise exception 'message % is for %, not %', pg_catalog.encode(p_id, 'hex'), dst, p_chain
      using errcode = 'TS004';
  end if;
  insert into tessera.message_executions (id, chain, tx, block, block_time, executor)
  values (p_id, p_chain, p_tx, p_block, p_block_time, p_executor)
  on conflict (id) do nothing;
  if found then
    return true;
  end if;
  select * into old from tessera.message_executions where id = p_id;
  if (old.chain::text, old.tx::bytea, old.block::bigint, old.block_time, old.executor::bytea)
     is distinct from (p_chain, p_tx, p_block, p_block_time, p_executor) then
    raise exception 'execution of % is already recorded with different data',
      pg_catalog.encode(p_id, 'hex') using errcode = 'TS001';
  end if;
  return false;
end
$$;

create function tessera_api.record_header_submitted(
  p_pending_id bytea, p_height bigint, p_trusted_height bigint, p_submitter bytea,
  p_header_hash bytea, p_app_hash bytea, p_deadline timestamptz,
  p_tx bytea, p_block bigint, p_block_time timestamptz)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  old tessera.tm_headers;
begin
  perform tessera.check_block_time(p_block_time);
  if p_deadline is null or p_deadline < p_block_time then
    raise exception 'deadline precedes submission' using errcode = 'TS004';
  end if;
  insert into tessera.tm_headers (pending_id, height, trusted_height, submitter, header_hash,
    app_hash, deadline, submitted_tx, submitted_block, submitted_block_time)
  values (p_pending_id, p_height, p_trusted_height, p_submitter, p_header_hash,
    p_app_hash, p_deadline, p_tx, p_block, p_block_time)
  on conflict (pending_id) do nothing;
  if found then
    return true;
  end if;
  select * into old from tessera.tm_headers where pending_id = p_pending_id;
  if (old.height::bigint, old.trusted_height::bigint, old.submitter::bytea, old.header_hash::bytea,
      old.app_hash::bytea, old.deadline, old.submitted_tx::bytea, old.submitted_block::bigint,
      old.submitted_block_time)
     is distinct from
     (p_height, p_trusted_height, p_submitter, p_header_hash, p_app_hash, p_deadline,
      p_tx, p_block, p_block_time) then
    raise exception 'header % is already recorded with different data',
      pg_catalog.encode(p_pending_id, 'hex') using errcode = 'TS001';
  end if;
  return false;
end
$$;

-- Pending → finalized | rejected | discarded | misbehaviour (SPEC §6.6). Submission and
-- resolution are events of the same contract, so the submission is always indexed first.
create function tessera_api.record_header_resolved(
  p_pending_id bytea, p_status text, p_challenger bytea, p_challenged_index integer,
  p_tx bytea, p_block bigint, p_block_time timestamptz)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  h tessera.tm_headers;
begin
  perform tessera.check_block_time(p_block_time);
  if p_status is null or p_status not in ('finalized', 'rejected', 'discarded', 'misbehaviour') then
    raise exception 'invalid resolution %', p_status using errcode = 'TS004';
  end if;
  select * into h from tessera.tm_headers where pending_id = p_pending_id for update;
  if not found then
    raise exception 'header % is not recorded', pg_catalog.encode(p_pending_id, 'hex')
      using errcode = 'TS002';
  end if;
  if h.status = 'pending' then
    if p_block < h.submitted_block or p_block_time < h.submitted_block_time then
      raise exception 'resolution precedes submission' using errcode = 'TS004';
    end if;
    update tessera.tm_headers
       set status = p_status, challenger = p_challenger, challenged_index = p_challenged_index,
           resolved_tx = p_tx, resolved_block = p_block, resolved_block_time = p_block_time
     where pending_id = p_pending_id;
    return true;
  end if;
  if (h.status, h.challenger::bytea, h.challenged_index, h.resolved_tx::bytea,
      h.resolved_block::bigint, h.resolved_block_time)
     is distinct from (p_status, p_challenger, p_challenged_index, p_tx, p_block, p_block_time) then
    raise exception 'header % is already %', pg_catalog.encode(p_pending_id, 'hex'), h.status
      using errcode = 'TS002';
  end if;
  return false;
end
$$;

create function tessera_api.record_eth_update(
  p_tx bytea, p_event_index integer, p_block bigint, p_block_time timestamptz,
  p_finalized_slot bigint, p_participants smallint, p_rotated boolean, p_submitter bytea)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  old tessera.eth_updates;
begin
  perform tessera.check_block_time(p_block_time);
  insert into tessera.eth_updates (tx, event_index, block, block_time, finalized_slot,
    participants, rotated, submitter)
  values (p_tx, p_event_index, p_block, p_block_time, p_finalized_slot,
    p_participants, p_rotated, p_submitter)
  on conflict (tx, event_index) do nothing;
  if found then
    return true;
  end if;
  select * into old from tessera.eth_updates where tx = p_tx and event_index = p_event_index;
  if (old.block::bigint, old.block_time, old.finalized_slot::bigint, old.participants,
      old.rotated, old.submitter::bytea)
     is distinct from (p_block, p_block_time, p_finalized_slot, p_participants, p_rotated, p_submitter) then
    raise exception 'update event is already recorded with different data' using errcode = 'TS001';
  end if;
  return false;
end
$$;

-- A block is proven once; a later proof of the same block is a no-op on chain. Two
-- different state roots for one block would mean the light client accepted a fork.
create function tessera_api.record_execution_header(
  p_block_number bigint, p_state_root bytea, p_tx bytea, p_block bigint, p_block_time timestamptz)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  root bytea;
begin
  perform tessera.check_block_time(p_block_time);
  insert into tessera.eth_execution_headers (block_number, state_root, proven_tx, proven_block,
    proven_block_time)
  values (p_block_number, p_state_root, p_tx, p_block, p_block_time)
  on conflict (block_number) do nothing;
  if found then
    return true;
  end if;
  select e.state_root into root from tessera.eth_execution_headers e where e.block_number = p_block_number;
  if root is distinct from p_state_root then
    raise exception 'execution block % already has a different state root', p_block_number
      using errcode = 'TS001';
  end if;
  return false;
end
$$;

create function tessera_api.record_bond_event(
  p_tx bytea, p_log_index integer, p_block bigint, p_block_time timestamptz, p_relayer bytea,
  p_kind text, p_amount numeric, p_challenger bytea, p_burned numeric)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  old tessera.bond_events;
begin
  perform tessera.check_block_time(p_block_time);
  insert into tessera.bond_events (tx, log_index, block, block_time, relayer, kind, amount,
    challenger, burned)
  values (p_tx, p_log_index, p_block, p_block_time, p_relayer, p_kind, p_amount,
    p_challenger, p_burned)
  on conflict (tx, log_index) do nothing;
  if found then
    return true;
  end if;
  select * into old from tessera.bond_events where tx = p_tx and log_index = p_log_index;
  if (old.block::bigint, old.block_time, old.relayer::bytea, old.kind, old.amount::numeric,
      old.challenger::bytea, old.burned::numeric)
     is distinct from (p_block, p_block_time, p_relayer, p_kind, p_amount, p_challenger, p_burned) then
    raise exception 'bond event is already recorded with different data' using errcode = 'TS001';
  end if;
  return false;
end
$$;

-- last_seen_at is the database's clock, never the caller's.
create function tessera_api.heartbeat(
  p_operator text, p_evm_address bytea, p_neutron_address bytea, p_roles text[],
  p_version text, p_started_at timestamptz)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  if p_started_at is null or p_started_at > pg_catalog.now() + interval '5 minutes' then
    raise exception 'start time is in the future' using errcode = 'TS004';
  end if;
  insert into tessera.relayers (operator, evm_address, neutron_address, roles, version,
    started_at, last_seen_at)
  values (p_operator, p_evm_address, p_neutron_address, p_roles, p_version,
    p_started_at, greatest(pg_catalog.now(), p_started_at))
  on conflict (operator) do update
    set evm_address = excluded.evm_address, neutron_address = excluded.neutron_address,
        roles = excluded.roles, version = excluded.version, started_at = excluded.started_at,
        last_seen_at = excluded.last_seen_at;
end
$$;

create function tessera_api.get_cursor(p_chain text, p_stream text)
returns bigint
language sql
stable
security definer
set search_path = ''
as $$
  select c.block::bigint from tessera.cursors c where c.chain = p_chain and c.stream = p_stream
$$;

-- Cursors only move forward. Call it in the same transaction as the block range's
-- records, so a crash leaves both or neither.
create function tessera_api.advance_cursor(p_chain text, p_stream text, p_block bigint)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  current_block bigint;
begin
  select c.block into current_block from tessera.cursors c
   where c.chain = p_chain and c.stream = p_stream for update;
  if current_block > p_block then
    raise exception 'cursor %/% would move back from % to %', p_chain, p_stream, current_block, p_block
      using errcode = 'TS003';
  end if;
  insert into tessera.cursors (chain, stream, block) values (p_chain, p_stream, p_block)
  on conflict (chain, stream) do update set block = excluded.block, updated_at = pg_catalog.now();
end
$$;

create function tessera_api.record_benchmark_run(
  p_kind text, p_network text, p_commit_sha text, p_started_at timestamptz,
  p_finished_at timestamptz, p_samples integer, p_params jsonb, p_results jsonb, p_raw_path text)
returns uuid
language sql
security definer
set search_path = ''
as $$
  insert into tessera.benchmark_runs (kind, network, commit_sha, started_at, finished_at,
    samples, params, results, raw_path)
  values (p_kind, p_network, p_commit_sha, p_started_at, p_finished_at,
    p_samples, coalesce(p_params, '{}'), p_results, p_raw_path)
  returning id
$$;

-- Messages from one chain with no recorded execution, oldest first.
create function tessera_api.pending_messages(p_src_chain text, p_limit integer)
returns table (id bytea, dst_chain text, src_app bytea, dst_app bytea, nonce numeric,
               payload bytea, fee numeric, sent_block bigint, sent_block_time timestamptz)
language plpgsql
stable
security definer
set search_path = ''
as $$
#variable_conflict use_column
begin
  if p_limit is null or p_limit not between 1 and 1000 then
    raise exception 'limit must be between 1 and 1000' using errcode = 'TS004';
  end if;
  return query
    select m.id::bytea, m.dst_chain::text, m.src_app::bytea, m.dst_app::bytea, m.nonce::numeric,
           m.payload, m.fee::numeric, m.sent_block::bigint, m.sent_block_time
      from tessera.messages m
     where m.src_chain = p_src_chain
       and not exists (select 1 from tessera.message_executions e where e.id = m.id)
     order by m.sent_block, m.id
     limit p_limit;
end
$$;

create function tessera_api.pending_headers(p_limit integer)
returns table (pending_id bytea, height bigint, submitter bytea, deadline timestamptz,
               submitted_tx bytea, submitted_block bigint)
language plpgsql
stable
security definer
set search_path = ''
as $$
#variable_conflict use_column
begin
  if p_limit is null or p_limit not between 1 and 1000 then
    raise exception 'limit must be between 1 and 1000' using errcode = 'TS004';
  end if;
  return query
    select h.pending_id::bytea, h.height::bigint, h.submitter::bytea, h.deadline,
           h.submitted_tx::bytea, h.submitted_block::bigint
      from tessera.tm_headers h
     where h.status = 'pending'
     order by h.deadline, h.pending_id
     limit p_limit;
end
$$;

-- The latest applied migration, so a relayer can refuse a schema older than it needs.
create function tessera_api.schema_version()
returns text
language sql
stable
security definer
set search_path = ''
as $$
  select max(version) from tessera_admin.migrations
$$;

call tessera_admin.seal_api();
