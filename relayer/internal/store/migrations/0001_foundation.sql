-- Roles, schemas and value types. Applied by `tessera migrate` (admin connection).
--
-- Layout:
--   tessera      index tables. Not exposed by the Supabase REST API.
--   tessera_api  the only way to write: validated SECURITY DEFINER functions.
--   public       read-only views for the website (anon, authenticated).
--
-- Roles:
--   tessera_writer   NOLOGIN. Owns the API functions; the only role with DML on the tables.
--   tessera_relayer  the relayer's login (the operator sets its password, docs/13-database).
--                    EXECUTE on tessera_api and nothing else: no table privilege at all.
--   anon, authenticated, service_role  Supabase's API roles. Created NOLOGIN on a plain
--                    Postgres so every later statement is the same on both.

do $$
begin
  if not exists (select 1 from pg_roles where rolname = 'tessera_writer') then
    create role tessera_writer nologin noinherit;
  end if;
  if not exists (select 1 from pg_roles where rolname = 'tessera_relayer') then
    create role tessera_relayer nologin noinherit;
  end if;
  if not exists (select 1 from pg_roles where rolname = 'anon') then
    create role anon nologin noinherit;
  end if;
  if not exists (select 1 from pg_roles where rolname = 'authenticated') then
    create role authenticated nologin noinherit;
  end if;
  if not exists (select 1 from pg_roles where rolname = 'service_role') then
    create role service_role nologin noinherit;
  end if;
end
$$;

-- The migrating role hands function ownership to tessera_writer (0003), which needs SET on it.
grant tessera_writer to current_user;

create schema tessera;
create schema tessera_api;
revoke all on schema tessera, tessera_api from public;

-- Functions are executable by PUBLIC by default, and per-schema default privileges cannot
-- take that away, so every function is revoked explicitly: tessera_admin.seal_api for the
-- API, 0004 for the rest. store.Audit fails the migration if one is missed.

-- Value types. Every column uses one of these or a check; there is no free-form input.
create domain tessera.chain_name as text check (value in ('sepolia', 'neutron'));
-- Message IDs, app addresses, tx hashes (keccak or sha256), state and header roots.
create domain tessera.hash32 as bytea check (octet_length(value) = 32);
-- Account bytes: 20 (EVM, Cosmos secp256k1) or 32 (Cosmos contract), SPEC §4.2, §8.2.
create domain tessera.account as bytea check (octet_length(value) in (20, 32));
create domain tessera.uint256 as numeric(78, 0) check (value >= 0 and value < 2::numeric ^ 256);
create domain tessera.uint64 as numeric(20, 0) check (value >= 0 and value < 2::numeric ^ 64);
create domain tessera.height as bigint check (value >= 0);
create domain tessera.slug as text check (value ~ '^[a-z0-9][a-z0-9_-]{0,62}$');

-- Called at the end of every migration that adds or replaces API functions: gives them
-- to tessera_writer and lets only tessera_relayer execute them. CREATE on the schema is
-- needed only for the ownership change, so it is granted and taken back here.
create procedure tessera_admin.seal_api()
language plpgsql
set search_path = ''
as $$
declare f regprocedure;
begin
  execute 'grant create on schema tessera_api to tessera_writer';
  for f in
    select p.oid::regprocedure from pg_catalog.pg_proc p
    where p.pronamespace = 'tessera_api'::regnamespace
  loop
    execute format('alter routine %s owner to tessera_writer', f);
    execute format('revoke all on routine %s from public, anon, authenticated, service_role', f);
    execute format('grant execute on routine %s to tessera_relayer', f);
  end loop;
  execute 'revoke create on schema tessera_api from tessera_writer';
end
$$;
revoke all on procedure tessera_admin.seal_api() from public;
