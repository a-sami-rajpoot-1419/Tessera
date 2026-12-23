-- The public forged-header demonstration. A visitor asks the website for one; the website
-- queues it here and the attacker's service (tessera-adversary -serve) picks it up. The two
-- share nothing but this table, so the service needs no open port and the website holds no
-- key.
--
-- Each forged header costs the attacker one minimum bond, so requests are limited for
-- everyone together: one per cooldown, and a number per day (tessera.attack_limits).

create table tessera.attack_requests (
  id           bigint generated always as identity primary key,
  requested_at timestamptz not null default now(),
  claimed_at   timestamptz,
  submitted_at timestamptz,
  failed_at    timestamptz,
  pending_id   tessera.hash32,
  height       tessera.height,
  tx           tessera.hash32,
  constraint attack_requests_claimed check (claimed_at is not null or (submitted_at is null and failed_at is null)),
  constraint attack_requests_one_outcome check (submitted_at is null or failed_at is null),
  constraint attack_requests_submitted check (num_nonnulls(submitted_at, pending_id, height, tx) in (0, 4))
);
create index attack_requests_requested on tessera.attack_requests (requested_at desc);

-- The attacker's service as it last reported: one row.
create table tessera.attacker (
  only_row    boolean primary key default true check (only_row),
  evm_address tessera.account not null check (octet_length(evm_address) = 20),
  ready       boolean not null, -- holds an unlocked bond to lose
  seen_at     timestamptz not null default now()
);

alter table tessera.attack_requests enable row level security;
alter table tessera.attacker enable row level security;
revoke all on tessera.attack_requests, tessera.attacker
  from public, anon, authenticated, service_role, tessera_relayer, tessera_web;
grant select, insert, update on tessera.attack_requests, tessera.attacker to tessera_writer;
create policy writer_all on tessera.attack_requests to tessera_writer using (true) with check (true);
create policy writer_all on tessera.attacker to tessera_writer using (true) with check (true);

create function tessera.attack_limits(out cooldown interval, out per_day integer)
language sql
immutable
set search_path = ''
as $$ select interval '10 minutes', 5 $$;

-- When the next request is accepted; null when one is accepted now. Attempts that never
-- reached the chain cost nothing and do not count towards the day.
create function tessera.next_attack_at()
returns timestamptz
language sql
stable
set search_path = ''
as $$
  select case when t.at > pg_catalog.now() then t.at end
    from (select greatest(
            (select max(r.requested_at) + l.cooldown from tessera.attack_requests r),
            (select r.requested_at + interval '1 day' from tessera.attack_requests r
              where r.failed_at is null
              order by r.requested_at desc offset l.per_day - 1 limit 1)) as at
            from tessera.attack_limits() l) t
$$;

revoke all on function tessera.attack_limits(), tessera.next_attack_at()
  from public, anon, authenticated, service_role, tessera_relayer, tessera_web;
grant execute on function tessera.attack_limits(), tessera.next_attack_at() to tessera_writer;

-- ── The website ──────────────────────────────────────────────────────────────

-- Queues a forged header, or says why not: 'queued', 'offline' (no attacker service),
-- 'unfunded' (its bond is gone) or 'cooldown' (with the time the next one is accepted).
create function tessera_web_api.request_attack()
returns table (outcome text, next_at timestamptz)
language plpgsql
security definer
set search_path = ''
as $$
declare
  a tessera.attacker;
  t timestamptz;
begin
  -- The row lock takes requests one at a time, so two visitors cannot share one slot.
  select * into a from tessera.attacker for update;
  if not found or a.seen_at < pg_catalog.now() - interval '1 minute' then
    return query select 'offline'::text, null::timestamptz;
    return;
  end if;
  t := tessera.next_attack_at();
  if t is not null then
    return query select 'cooldown'::text, t;
  elsif not a.ready then
    return query select 'unfunded'::text, null::timestamptz;
  else
    insert into tessera.attack_requests default values;
    return query select 'queued'::text, tessera.next_attack_at();
  end if;
end
$$;

-- The attacker's state and the latest request, always one row.
create function tessera_web_api.attack_state()
returns table (online boolean, ready boolean, evm_address text, next_at timestamptz,
  cooldown_seconds integer, per_day integer, requested_at timestamptz, stage text,
  pending_id text, height bigint, tx text)
language sql
stable
security definer
set search_path = ''
as $$
  select coalesce(a.seen_at >= pg_catalog.now() - interval '1 minute', false),
         coalesce(a.ready, false),
         '0x' || pg_catalog.encode(a.evm_address, 'hex'),
         tessera.next_attack_at(),
         pg_catalog.date_part('epoch', l.cooldown)::integer,
         l.per_day,
         r.requested_at,
         case when r.id is null then null
              when r.submitted_at is not null then 'submitted'
              when r.failed_at is not null then 'failed'
              -- Not picked up in time, or the service stopped halfway: it is never retried.
              when coalesce(r.claimed_at, r.requested_at) < pg_catalog.now() - interval '5 minutes' then 'failed'
              when r.claimed_at is not null then 'forging'
              else 'queued' end,
         '0x' || pg_catalog.encode(r.pending_id, 'hex'),
         r.height::bigint,
         '0x' || pg_catalog.encode(r.tx, 'hex')
    from tessera.attack_limits() l
    left join tessera.attacker a on true
    left join lateral (select * from tessera.attack_requests q order by q.requested_at desc, q.id desc limit 1) r on true
$$;

-- ── The attacker's service ───────────────────────────────────────────────────

-- Reports that the service is alive and whether it can pay, and claims a waiting request
-- when it can: the request's id, or null. A claimed request is never handed out again, so a
-- crash can lose a demonstration but not run it twice.
create function tessera_api.poll_attack(p_evm_address bytea, p_ready boolean)
returns bigint
language plpgsql
security definer
set search_path = ''
as $$
declare
  claimed bigint;
begin
  insert into tessera.attacker (evm_address, ready) values (p_evm_address, p_ready)
  on conflict (only_row) do update
    set evm_address = excluded.evm_address, ready = excluded.ready, seen_at = pg_catalog.now();
  if p_ready then
    update tessera.attack_requests set claimed_at = pg_catalog.now()
     where id = (select r.id from tessera.attack_requests r
                  where r.claimed_at is null and r.requested_at > pg_catalog.now() - interval '5 minutes'
                  order by r.requested_at limit 1 for update skip locked)
    returning id into claimed;
  end if;
  return claimed;
end
$$;

-- Records how a claimed request ended: the submitted header, or nulls when none was.
create function tessera_api.finish_attack(p_id bigint, p_pending_id bytea, p_height bigint, p_tx bytea)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  update tessera.attack_requests
     set submitted_at = case when p_tx is not null then pg_catalog.now() end,
         failed_at = case when p_tx is null then pg_catalog.now() end,
         pending_id = p_pending_id, height = p_height, tx = p_tx
   where id = p_id and claimed_at is not null and submitted_at is null and failed_at is null;
  if not found then
    raise exception 'attack request % is not waiting for an outcome', p_id using errcode = 'TS002';
  end if;
end
$$;

call tessera_admin.seal_api();
call tessera_admin.seal_web_api();
