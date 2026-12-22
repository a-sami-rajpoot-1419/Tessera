-- The website's server: its own least-privilege login, relayer self-reports and a shared
-- rate limiter. Additive: earlier objects only gain grants and read policies for the new
-- role.
--
-- Roles:
--   tessera_web  the website server's login (the operator sets its password, docs/13-database).
--                SELECT on the public views and the rows behind them, and EXECUTE on
--                tessera_web_api. It writes nothing directly.
--
-- Layout:
--   tessera_web_api  validated SECURITY DEFINER functions the website calls: record a signed
--                    relayer report, count a rate-limit hit. Owned by tessera_writer.

do $$
begin
  if not exists (select 1 from pg_roles where rolname = 'tessera_web') then
    create role tessera_web nologin noinherit;
  end if;
end
$$;

create schema tessera_web_api;
revoke all on schema tessera_web_api from public;

-- ── Tables ───────────────────────────────────────────────────────────────────

-- A relayer's own report of what it runs and how far its indexer has synced. The website
-- accepts one only after checking its EIP-712 signature by evm_address and that the address
-- holds a bond on-chain; this table keeps the latest per address.
create table tessera.relayer_reports (
  evm_address     tessera.account primary key,
  neutron_address tessera.account,
  operator        tessera.slug not null,
  roles           text[] not null,
  version         text not null,
  sepolia_block   tessera.height,
  neutron_height  tessera.height,
  issued_at       timestamptz not null,
  received_at     timestamptz not null default now(),
  first_seen_at   timestamptz not null default now(),
  constraint relayer_reports_evm_address check (octet_length(evm_address) = 20),
  constraint relayer_reports_roles check (cardinality(roles) between 1 and 5
    and roles <@ array['header-relay', 'watcher', 'eth-updater', 'executor', 'indexer']),
  constraint relayer_reports_version check (version ~ '^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$'),
  constraint relayer_reports_times check (first_seen_at <= received_at)
);
create index relayer_reports_received on tessera.relayer_reports (received_at desc);

-- One fixed-window counter per key. The key is a hash the website derives from the client
-- and the endpoint class, so no address or IP is stored.
create table tessera.rate_limits (
  key          bytea primary key,
  window_start timestamptz not null,
  hits         integer not null,
  constraint rate_limits_key check (octet_length(key) = 32),
  constraint rate_limits_hits check (hits >= 1)
);
create index rate_limits_window on tessera.rate_limits (window_start);

-- Indexes for the per-account and per-relayer lookups below. messages_id_hex matches the
-- id expression of public.messages, so a lookup by the view's id uses an index.
create index messages_id_hex on tessera.messages (('0x' || encode(id, 'hex')));
create index messages_recipient on tessera.messages (recipient) where recipient is not null;
create index message_executions_executor on tessera.message_executions (executor);
create index tm_headers_submitter on tessera.tm_headers (submitter);
create index tm_headers_challenger on tessera.tm_headers (challenger) where challenger is not null;
create index eth_updates_submitter on tessera.eth_updates (submitter);
create index bond_events_challenger on tessera.bond_events (challenger) where challenger is not null;

-- Start from nothing, whatever default privileges the server applied.
revoke all on tessera.relayer_reports, tessera.rate_limits
  from public, anon, authenticated, service_role, tessera_relayer;

alter table tessera.relayer_reports enable row level security;
alter table tessera.rate_limits enable row level security;
create policy writer_all on tessera.relayer_reports to tessera_writer using (true) with check (true);
create policy writer_all on tessera.rate_limits to tessera_writer using (true) with check (true);

-- ── Write API ────────────────────────────────────────────────────────────────

-- Records a report the website has verified. A report older than the stored one is a replay
-- and is refused; one issued far from the database clock is refused too.
create function tessera_web_api.record_relayer_report(
  p_evm_address bytea, p_neutron_address bytea, p_operator text, p_roles text[],
  p_version text, p_sepolia_block bigint, p_neutron_height bigint, p_issued_at timestamptz)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  stored timestamptz;
begin
  if p_issued_at is null or p_issued_at > pg_catalog.now() + interval '2 minutes'
     or p_issued_at < pg_catalog.now() - interval '5 minutes' then
    raise exception 'report time is outside the accepted window' using errcode = 'TS005';
  end if;
  select r.issued_at into stored from tessera.relayer_reports r
   where r.evm_address = p_evm_address for update;
  if stored is not null and p_issued_at <= stored then
    raise exception 'report is not newer than the stored one' using errcode = 'TS006';
  end if;
  insert into tessera.relayer_reports (evm_address, neutron_address, operator, roles, version,
    sepolia_block, neutron_height, issued_at)
  values (p_evm_address, p_neutron_address, p_operator, p_roles, p_version,
    p_sepolia_block, p_neutron_height, p_issued_at)
  on conflict (evm_address) do update
    set neutron_address = excluded.neutron_address, operator = excluded.operator,
        roles = excluded.roles, version = excluded.version,
        sepolia_block = excluded.sepolia_block, neutron_height = excluded.neutron_height,
        issued_at = excluded.issued_at, received_at = pg_catalog.now();
end
$$;

-- Counts one hit for p_key in the current fixed window and says whether it is allowed.
-- Rows idle for a day are pruned now and then, so the table stays small.
create function tessera_web_api.rate_limit_hit(p_key bytea, p_window_seconds integer, p_limit integer)
returns table (allowed boolean, remaining integer, reset_at timestamptz)
language plpgsql
security definer
set search_path = ''
as $$
declare
  w timestamptz;
  h integer;
begin
  if p_window_seconds is null or p_window_seconds not between 1 and 3600
     or p_limit is null or p_limit not between 1 and 100000 then
    raise exception 'invalid rate limit' using errcode = 'TS007';
  end if;
  w := pg_catalog.to_timestamp(pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.now()) / p_window_seconds) * p_window_seconds);
  insert into tessera.rate_limits as r (key, window_start, hits) values (p_key, w, 1)
  on conflict (key) do update
    set hits = case when r.window_start = excluded.window_start then r.hits + 1 else 1 end,
        window_start = excluded.window_start
  returning r.hits into h;
  if pg_catalog.random() < 0.01 then
    delete from tessera.rate_limits where window_start < pg_catalog.now() - interval '1 day';
  end if;
  return query select h <= p_limit, greatest(p_limit - h, 0), w + pg_catalog.make_interval(secs => p_window_seconds);
end
$$;

-- Like tessera_admin.seal_api, for the website's API: owned by tessera_writer, executable by
-- tessera_web alone.
create procedure tessera_admin.seal_web_api()
language plpgsql
set search_path = ''
as $$
declare f regprocedure;
begin
  execute 'grant create on schema tessera_web_api to tessera_writer';
  for f in
    select p.oid::regprocedure from pg_catalog.pg_proc p
    where p.pronamespace = 'tessera_web_api'::regnamespace
  loop
    execute format('alter routine %s owner to tessera_writer', f);
    execute format('revoke all on routine %s from public, anon, authenticated, service_role, tessera_relayer', f);
    execute format('grant execute on routine %s to tessera_web', f);
  end loop;
  execute 'revoke create on schema tessera_web_api from tessera_writer';
end
$$;
revoke all on procedure tessera_admin.seal_web_api() from public, anon, authenticated, service_role;

-- The limiter prunes its own stale rows; this is the one table tessera_writer may delete from.
grant select, insert, update on tessera.relayer_reports to tessera_writer;
grant select, insert, update, delete on tessera.rate_limits to tessera_writer;

-- ── Read access ──────────────────────────────────────────────────────────────

grant usage on schema tessera, tessera_web_api to tessera_web;
grant select on tessera.messages, tessera.message_executions, tessera.tm_headers,
  tessera.eth_updates, tessera.eth_execution_headers, tessera.bond_events, tessera.relayers,
  tessera.benchmark_runs, tessera.relayer_reports, tessera.cursors to tessera_web;
grant select on tessera.relayer_reports to anon, authenticated, service_role;

do $$
declare t text;
begin
  foreach t in array array['messages', 'message_executions', 'tm_headers', 'eth_updates',
                           'eth_execution_headers', 'bond_events', 'relayers', 'benchmark_runs'] loop
    execute format('alter policy public_read on tessera.%I to anon, authenticated, service_role, tessera_web', t);
  end loop;
end
$$;
create policy public_read on tessera.relayer_reports for select
  to anon, authenticated, service_role, tessera_web using (true);
-- Indexer progress is shown to the website's server only, not the REST API.
create policy web_read on tessera.cursors for select to tessera_web using (true);

create view public.relayer_reports with (security_invoker = true) as
select '0x' || encode(r.evm_address, 'hex')       as evm_address,
       '0x' || encode(r.neutron_address, 'hex')   as neutron_address,
       r.operator::text                           as operator,
       r.roles,
       r.version,
       r.sepolia_block::bigint                    as sepolia_block,
       r.neutron_height::bigint                   as neutron_height,
       r.issued_at,
       r.received_at,
       r.first_seen_at
  from tessera.relayer_reports r;

create view public.indexer_cursors with (security_invoker = true) as
select c.chain::text as chain, c.stream::text as stream, c.block::bigint as block, c.updated_at
  from tessera.cursors c;

-- A wallet's transfers, newest first, with the same columns as public.messages. The filter
-- runs on the indexed byte columns before the per-row stage is computed.
create function public.account_transfers(p_account text, p_limit integer)
returns setof public.messages
language sql
stable
security invoker
set search_path = ''
as $$
  select v.*
    from (select m.id from tessera.messages m
           where p_account ~ '^0x([0-9a-f]{40}|[0-9a-f]{64})$'
             and (m.sender = pg_catalog.decode(pg_catalog.substr(p_account, 3), 'hex')
                  or m.recipient = pg_catalog.decode(pg_catalog.substr(p_account, 3), 'hex'))
           order by m.sent_block_time desc
           limit least(greatest(coalesce(p_limit, 50), 1), 200)) ids
    join lateral (select * from public.messages pm
                   where pm.id = '0x' || pg_catalog.encode(ids.id, 'hex')) v on true
   order by v.sent_block_time desc
$$;

-- What one relayer did, newest first: headers it submitted, challenges it won, messages it
-- executed, light-client updates it applied and its bond events. Either address may be null.
create function public.relayer_activity(p_evm text, p_neutron text, p_limit integer)
returns table (kind text, chain text, block bigint, block_time timestamptz, tx text, detail jsonb)
language sql
stable
security invoker
set search_path = ''
as $$
  with a as (
    select case when p_evm ~ '^0x[0-9a-f]{40}$' then pg_catalog.decode(pg_catalog.substr(p_evm, 3), 'hex') end as evm,
           case when p_neutron ~ '^0x([0-9a-f]{40}|[0-9a-f]{64})$' then pg_catalog.decode(pg_catalog.substr(p_neutron, 3), 'hex') end as neu,
           least(greatest(coalesce(p_limit, 50), 1), 200) as n
  ), rows as (
    (select 'header_submitted', 'sepolia', h.submitted_block::bigint, h.submitted_block_time,
            '0x' || pg_catalog.encode(h.submitted_tx, 'hex'),
            pg_catalog.jsonb_build_object('height', h.height::bigint, 'status', h.status)
       from tessera.tm_headers h, a where h.submitter = a.evm
      order by h.submitted_block_time desc limit (select n from a))
    union all
    (select 'challenge_won', 'sepolia', h.resolved_block::bigint, h.resolved_block_time,
            '0x' || pg_catalog.encode(h.resolved_tx, 'hex'),
            pg_catalog.jsonb_build_object('height', h.height::bigint, 'index', h.challenged_index)
       from tessera.tm_headers h, a where h.challenger = a.evm
      order by h.resolved_block_time desc nulls last limit (select n from a))
    union all
    (select 'message_executed', m.dst_chain::text, e.block::bigint, e.block_time,
            '0x' || pg_catalog.encode(e.tx, 'hex'),
            pg_catalog.jsonb_build_object('id', '0x' || pg_catalog.encode(m.id, 'hex'),
              'amount', m.amount::text, 'fee', m.fee::text)
       from tessera.message_executions e join tessera.messages m on m.id = e.id, a
      where e.executor in (a.evm, a.neu)
      order by e.block_time desc limit (select n from a))
    union all
    (select 'eth_update', 'neutron', u.block::bigint, u.block_time,
            '0x' || pg_catalog.encode(u.tx, 'hex'),
            pg_catalog.jsonb_build_object('finalized_slot', u.finalized_slot::bigint, 'rotated', u.rotated)
       from tessera.eth_updates u, a where u.submitter = a.neu
      order by u.block_time desc limit (select n from a))
    union all
    (select 'bond_' || b.kind, 'sepolia', b.block::bigint, b.block_time,
            '0x' || pg_catalog.encode(b.tx, 'hex'),
            pg_catalog.jsonb_build_object('amount', b.amount::text, 'burned', b.burned::text,
              'challenger', '0x' || pg_catalog.encode(b.challenger, 'hex'))
       from tessera.bond_events b, a where b.relayer = a.evm
      order by b.block_time desc limit (select n from a))
  )
  select * from rows order by 4 desc nulls last limit (select n from a)
$$;

revoke all on public.relayer_reports, public.indexer_cursors
  from public, anon, authenticated, service_role;
revoke all on function public.account_transfers(text, integer), public.relayer_activity(text, text, integer)
  from public;
grant select on public.relayer_reports to anon, authenticated, service_role, tessera_web;
grant select on public.indexer_cursors to tessera_web;
grant select on public.messages, public.tm_headers, public.eth_updates, public.eth_execution_headers,
  public.bond_events, public.relayers, public.benchmark_runs to tessera_web;
grant execute on function public.account_transfers(text, integer), public.relayer_activity(text, text, integer)
  to anon, authenticated, service_role, tessera_web;

call tessera_admin.seal_web_api();
