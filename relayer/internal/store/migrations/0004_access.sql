-- Privileges, row-level security and the website's read-only views.
--
-- Who can do what after this migration (checked by store tests against the catalog):
--   tessera_writer   select, insert, update on tessera tables; no delete, truncate or DDL.
--   tessera_relayer  usage on tessera_api and execute on its functions. Nothing else.
--   anon, authenticated, service_role  select on the public views below. The views run
--                    with the caller's rights, so these roles also get select on the tables
--                    behind them (not cursors) under a read-only policy. The tessera schema
--                    is not exposed by the REST API; the views are the public interface.

-- Start from nothing, whatever default privileges the server applied.
revoke all on all tables in schema tessera from public, anon, authenticated, service_role;
revoke all on function tessera.check_block_time(timestamptz)
  from public, anon, authenticated, service_role, tessera_relayer;
revoke all on tessera_admin.migrations from public, anon, authenticated, service_role;
revoke all on procedure tessera_admin.seal_api() from public, anon, authenticated, service_role;

grant usage on schema tessera to tessera_writer;
grant select, insert, update on all tables in schema tessera to tessera_writer;
grant execute on function tessera.check_block_time(timestamptz) to tessera_writer;
grant usage on schema tessera_admin to tessera_writer;
grant select on tessera_admin.migrations to tessera_writer;
grant usage on schema tessera_api to tessera_relayer;

grant usage on schema tessera to anon, authenticated, service_role;
grant select on tessera.messages, tessera.message_executions, tessera.tm_headers,
  tessera.eth_updates, tessera.eth_execution_headers, tessera.bond_events, tessera.relayers,
  tessera.benchmark_runs to anon, authenticated, service_role;

do $$
declare t text;
begin
  foreach t in array array['messages', 'message_executions', 'tm_headers', 'eth_updates',
                           'eth_execution_headers', 'bond_events', 'relayers', 'cursors',
                           'benchmark_runs'] loop
    execute format('create policy writer_all on tessera.%I to tessera_writer using (true) with check (true)', t);
    if t <> 'cursors' then
      execute format('create policy public_read on tessera.%I for select to anon, authenticated, service_role using (true)', t);
    end if;
  end loop;
end
$$;

-- ── Public views ─────────────────────────────────────────────────────────────
-- Explicit columns, so a new table column is never published by accident. Byte values are
-- 0x-hex and 256-bit and 64-bit integers are decimal text: JSON numbers lose precision
-- above 2^53.

create view public.messages with (security_invoker = true) as
select '0x' || encode(m.id, 'hex')                as id,
       m.src_chain::text                          as src_chain,
       m.dst_chain::text                          as dst_chain,
       '0x' || encode(m.src_app, 'hex')           as src_app,
       '0x' || encode(m.dst_app, 'hex')           as dst_app,
       m.nonce::text                              as nonce,
       '0x' || encode(m.sender, 'hex')            as sender,
       '0x' || encode(m.recipient, 'hex')         as recipient,
       m.amount::text                             as amount,
       m.fee::text                                as fee,
       '0x' || encode(m.sent_tx, 'hex')           as sent_tx,
       m.sent_block::bigint                       as sent_block,
       m.sent_block_time,
       '0x' || encode(e.tx, 'hex')                as executed_tx,
       e.block::bigint                            as executed_block,
       e.block_time                               as executed_block_time,
       '0x' || encode(e.executor, 'hex')          as executor,
       -- SPEC §6.7: a Neutron message at height H is proven against the app hash in header H+1.
       -- SPEC §7.2: a Sepolia message in block B is proven against the state root of any block >= B.
       case
         when e.id is not null then 'executed'
         when m.src_chain = 'neutron' and exists (
           select 1 from tessera.tm_headers h where h.status = 'finalized' and h.height > m.sent_block) then 'provable'
         when m.src_chain = 'sepolia' and exists (
           select 1 from tessera.eth_execution_headers x where x.block_number >= m.sent_block) then 'provable'
         else 'sent'
       end                                        as stage,
       extract(epoch from (e.block_time - m.sent_block_time)) as latency_seconds
  from tessera.messages m
  left join tessera.message_executions e on e.id = m.id;

create view public.tm_headers with (security_invoker = true) as
select '0x' || encode(h.pending_id, 'hex')        as pending_id,
       h.height::bigint                           as height,
       h.trusted_height::bigint                   as trusted_height,
       '0x' || encode(h.submitter, 'hex')         as submitter,
       '0x' || encode(h.header_hash, 'hex')       as header_hash,
       '0x' || encode(h.app_hash, 'hex')          as app_hash,
       h.deadline,
       h.status,
       '0x' || encode(h.challenger, 'hex')        as challenger,
       h.challenged_index,
       '0x' || encode(h.submitted_tx, 'hex')      as submitted_tx,
       h.submitted_block::bigint                  as submitted_block,
       h.submitted_block_time,
       '0x' || encode(h.resolved_tx, 'hex')       as resolved_tx,
       h.resolved_block::bigint                   as resolved_block,
       h.resolved_block_time
  from tessera.tm_headers h;

create view public.eth_updates with (security_invoker = true) as
select '0x' || encode(u.tx, 'hex')                as tx,
       u.event_index,
       u.block::bigint                            as block,
       u.block_time,
       u.finalized_slot::bigint                   as finalized_slot,
       u.participants,
       u.rotated,
       '0x' || encode(u.submitter, 'hex')         as submitter
  from tessera.eth_updates u;

create view public.eth_execution_headers with (security_invoker = true) as
select x.block_number::bigint                     as block_number,
       '0x' || encode(x.state_root, 'hex')        as state_root,
       '0x' || encode(x.proven_tx, 'hex')         as proven_tx,
       x.proven_block::bigint                     as proven_block,
       x.proven_block_time
  from tessera.eth_execution_headers x;

create view public.bond_events with (security_invoker = true) as
select '0x' || encode(b.tx, 'hex')                as tx,
       b.log_index,
       b.block::bigint                            as block,
       b.block_time,
       '0x' || encode(b.relayer, 'hex')           as relayer,
       b.kind,
       b.amount::text                             as amount,
       '0x' || encode(b.challenger, 'hex')        as challenger,
       b.burned::text                             as burned
  from tessera.bond_events b;

create view public.relayers with (security_invoker = true) as
select r.operator::text                           as operator,
       '0x' || encode(r.evm_address, 'hex')       as evm_address,
       '0x' || encode(r.neutron_address, 'hex')   as neutron_address,
       r.roles,
       r.version,
       r.started_at,
       r.last_seen_at
  from tessera.relayers r;

create view public.benchmark_runs with (security_invoker = true) as
select b.id, b.kind::text as kind, b.network::text as network, b.commit_sha, b.started_at,
       b.finished_at, b.samples, b.params, b.results, b.raw_path
  from tessera.benchmark_runs b;

-- Supabase's default privileges give the API roles every privilege on new public objects;
-- reset to read-only.
revoke all on public.messages, public.tm_headers, public.eth_updates, public.eth_execution_headers,
  public.bond_events, public.relayers, public.benchmark_runs
  from public, anon, authenticated, service_role;
grant select on public.messages, public.tm_headers, public.eth_updates, public.eth_execution_headers,
  public.bond_events, public.relayers, public.benchmark_runs
  to anon, authenticated, service_role;
