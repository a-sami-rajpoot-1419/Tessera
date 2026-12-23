-- Tendermint client starts (SPEC §10): the client begins from an owner-chosen state at
-- deployment and again at every recovery, which drops all earlier states and pending
-- headers. The index keeps those headers as history but must not call a message provable
-- because of one.

create table tessera.tm_recoveries (
  tx          tessera.hash32 not null,
  log_index   integer not null,
  block       tessera.height not null,
  block_time  timestamptz not null,
  height      tessera.height not null,
  app_hash    tessera.hash32 not null,
  observed_at timestamptz not null default now(),
  primary key (tx, log_index),
  constraint tm_recoveries_log_index check (log_index >= 0),
  constraint tm_recoveries_height check (height > 0)
);
create index tm_recoveries_block on tessera.tm_recoveries (block desc, log_index desc);

alter table tessera.tm_recoveries enable row level security;
revoke all on tessera.tm_recoveries from public, anon, authenticated, service_role, tessera_relayer, tessera_web;
grant select, insert on tessera.tm_recoveries to tessera_writer;
grant select on tessera.tm_recoveries to anon, authenticated, service_role, tessera_web;
create policy writer_all on tessera.tm_recoveries to tessera_writer using (true) with check (true);
create policy public_read on tessera.tm_recoveries for select
  to anon, authenticated, service_role, tessera_web using (true);

create function tessera_api.record_tm_recovery(
  p_tx bytea, p_log_index integer, p_block bigint, p_block_time timestamptz,
  p_height bigint, p_app_hash bytea)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  old tessera.tm_recoveries;
begin
  perform tessera.check_block_time(p_block_time);
  insert into tessera.tm_recoveries (tx, log_index, block, block_time, height, app_hash)
  values (p_tx, p_log_index, p_block, p_block_time, p_height, p_app_hash)
  on conflict (tx, log_index) do nothing;
  if found then
    return true;
  end if;
  select * into old from tessera.tm_recoveries where tx = p_tx and log_index = p_log_index;
  if (old.block::bigint, old.block_time, old.height::bigint, old.app_hash::bytea)
     is distinct from (p_block, p_block_time, p_height, p_app_hash) then
    raise exception 'recovery event is already recorded with different data' using errcode = 'TS001';
  end if;
  return false;
end
$$;
call tessera_admin.seal_api();

-- superseded: a recovery dropped this header. Comparing blocks is exact for a finalized
-- header: one finalized under the new start was submitted at least a challenge window after
-- it, so it is never in the recovery's own block. A pending one submitted in that very
-- block counts as current until it resolves.
create or replace view public.tm_headers with (security_invoker = true) as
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
       h.resolved_block_time,
       exists (select 1 from tessera.tm_recoveries r
                where r.block > h.submitted_block or r.block >= h.resolved_block) as superseded
  from tessera.tm_headers h;

-- As in 0006, except that a Neutron message is provable only against the client's current
-- states: the one it last started from, and headers finalized since.
create or replace view public.messages with (security_invoker = true) as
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
         when m.src_chain = 'neutron' and (
           exists (
             select 1 from tessera.tm_headers h
              where h.status = 'finalized' and h.height > m.sent_block
                and not exists (select 1 from tessera.tm_recoveries r where r.block >= h.resolved_block))
           or (select r.height from tessera.tm_recoveries r
                order by r.block desc, r.log_index desc limit 1) > m.sent_block) then 'provable'
         when m.src_chain = 'sepolia' and exists (
           select 1 from tessera.eth_execution_headers x where x.block_number >= m.sent_block) then 'provable'
         else 'sent'
       end                                        as stage,
       extract(epoch from (e.block_time - m.sent_block_time)) as latency_seconds,
       '0x' || encode(m.payload, 'hex')           as payload
  from tessera.messages m
  left join tessera.message_executions e on e.id = m.id;
