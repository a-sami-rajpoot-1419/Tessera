package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// auditSQL lists every way the database differs from the access model in
// migrations/0004_access.sql and 0005_web.sql, one row per violation. It reads only the
// catalog, so it checks what the server actually enforces, whatever the migration files say.
const auditSQL = `
with api_roles(r) as (values ('anon'), ('authenticated'), ('service_role')),
     outsiders(r) as (select r from api_roles union all values ('tessera_relayer'), ('tessera_web')),
     write_privs(p) as (values ('INSERT'), ('UPDATE'), ('DELETE'), ('TRUNCATE'), ('REFERENCES'), ('TRIGGER')),
     ours(oid) as (
       select c.oid from pg_class c
        where c.relnamespace in ('tessera'::regnamespace, 'tessera_admin'::regnamespace, 'public'::regnamespace)
          and c.relkind in ('r', 'p', 'v', 'm', 'f'))
-- API functions: definer, owned by the writer, empty search_path, no dynamic SQL,
-- executable by the relayer and by nobody else.
select format('function %s: %s', p.oid::regprocedure, v)
  from pg_proc p
 cross join lateral (values
   (case when not p.prosecdef then 'is not SECURITY DEFINER' end),
   (case when pg_get_userbyid(p.proowner) <> 'tessera_writer' then 'is owned by ' || pg_get_userbyid(p.proowner) end),
   (case when not coalesce(p.proconfig @> array['search_path=""'], false) then 'does not set an empty search_path' end),
   (case when p.prosrc ~* '\mexecute\M' then 'uses dynamic SQL' end),
   (case when not has_function_privilege('tessera_relayer', p.oid, 'EXECUTE') then 'is not executable by tessera_relayer' end)
 ) x(v)
 where p.pronamespace = 'tessera_api'::regnamespace and v is not null
union all
-- The website's functions: the same rules, executable by tessera_web alone.
select format('function %s: %s', p.oid::regprocedure, v)
  from pg_proc p
 cross join lateral (values
   (case when not p.prosecdef then 'is not SECURITY DEFINER' end),
   (case when pg_get_userbyid(p.proowner) <> 'tessera_writer' then 'is owned by ' || pg_get_userbyid(p.proowner) end),
   (case when not coalesce(p.proconfig @> array['search_path=""'], false) then 'does not set an empty search_path' end),
   (case when p.prosrc ~* '\mexecute\M' then 'uses dynamic SQL' end),
   (case when not has_function_privilege('tessera_web', p.oid, 'EXECUTE') then 'is not executable by tessera_web' end)
 ) x(v)
 where p.pronamespace = 'tessera_web_api'::regnamespace and v is not null
union all
select format('function %s: executable by %s', p.oid::regprocedure, o.r)
  from pg_proc p cross join outsiders o
 where p.pronamespace = 'tessera_web_api'::regnamespace and o.r <> 'tessera_web'
   and has_function_privilege(o.r, p.oid, 'EXECUTE')
union all
select format('function %s: executable by tessera_web', p.oid::regprocedure)
  from pg_proc p
 where p.pronamespace in ('tessera'::regnamespace, 'tessera_api'::regnamespace)
   and has_function_privilege('tessera_web', p.oid, 'EXECUTE')
union all
select format('function %s: executable by PUBLIC', p.oid::regprocedure)
  from pg_proc p
 where p.pronamespace in ('tessera'::regnamespace, 'tessera_api'::regnamespace, 'tessera_web_api'::regnamespace)
   and (p.proacl is null or exists (select 1 from aclexplode(p.proacl) a where a.grantee = 0))
union all
select format('function %s: executable by %s', p.oid::regprocedure, o.r)
  from pg_proc p cross join outsiders o
 where (p.pronamespace = 'tessera'::regnamespace
        or (p.pronamespace = 'tessera_api'::regnamespace and o.r <> 'tessera_relayer'))
   and has_function_privilege(o.r, p.oid, 'EXECUTE')
union all
-- Tables: row-level security on, and only the writer may change them.
select format('table %s: row-level security is off', c.oid::regclass)
  from pg_class c
 where c.relnamespace = 'tessera'::regnamespace and c.relkind in ('r', 'p') and not c.relrowsecurity
union all
select format('%s: %s has %s', c.oid::regclass, o.r, w.p)
  from ours c cross join outsiders o cross join write_privs w
 where has_table_privilege(o.r, c.oid, w.p)
union all
select format('%s: tessera_writer has %s', c.oid::regclass, w.p)
  from ours c cross join write_privs w
 where w.p in ('DELETE', 'TRUNCATE', 'REFERENCES', 'TRIGGER') and has_table_privilege('tessera_writer', c.oid, w.p)
   -- The rate limiter prunes its own stale windows (0005_web.sql).
   and not (c.oid = 'tessera.rate_limits'::regclass and w.p = 'DELETE')
union all
-- The relayer reads only through the API; cursors are private to the website's server, rate
-- limits to the limiter, migration records to the migrator.
select format('%s: tessera_relayer has SELECT', c.oid::regclass)
  from ours c where has_table_privilege('tessera_relayer', c.oid, 'SELECT')
union all
select format('%s: %s has SELECT', c.oid::regclass, a.r)
  from pg_class c cross join api_roles a
 where c.oid in ('tessera.cursors'::regclass, 'tessera.rate_limits'::regclass,
                 'public.indexer_cursors'::regclass, 'tessera_admin.migrations'::regclass)
   and has_table_privilege(a.r, c.oid, 'SELECT')
union all
select format('%s: tessera_web has SELECT', c.oid::regclass)
  from pg_class c
 where c.oid in ('tessera.rate_limits'::regclass, 'tessera_admin.migrations'::regclass)
   and has_table_privilege('tessera_web', c.oid, 'SELECT')
union all
-- Public views run with the caller's rights, so row-level security applies to readers.
select format('view %s: not security_invoker', c.oid::regclass)
  from pg_class c
 where c.relnamespace = 'public'::regnamespace and c.relkind = 'v'
   and not coalesce(c.reloptions @> array['security_invoker=true'], false)
union all
-- Schemas: nobody outside the migration role creates objects; the relayer sees only the API.
select format('schema %s: %s has %s', s.n, o.r, s.p)
  from (values ('public', 'CREATE'), ('tessera', 'CREATE'), ('tessera_api', 'CREATE'),
               ('tessera_admin', 'CREATE'), ('tessera_admin', 'USAGE'), ('tessera_api', 'USAGE'),
               ('tessera_web_api', 'CREATE'), ('tessera_web_api', 'USAGE')) s(n, p)
 cross join outsiders o
 where not (o.r = 'tessera_relayer' and s.n = 'tessera_api' and s.p = 'USAGE')
   and not (o.r = 'tessera_web' and s.n = 'tessera_web_api' and s.p = 'USAGE')
   and has_schema_privilege(o.r, s.n, s.p)
union all
select format('schema %s: tessera_relayer has USAGE', s.n)
  from (values ('tessera'), ('tessera_admin')) s(n)
 where has_schema_privilege('tessera_relayer', s.n, 'USAGE')
union all
select format('schema %s: tessera_writer has CREATE', s.n)
  from (values ('public'), ('tessera'), ('tessera_api'), ('tessera_web_api'), ('tessera_admin')) s(n)
 where has_schema_privilege('tessera_writer', s.n, 'CREATE')
order by 1`

// Audit returns every violation of the access model, or none. Run it with the admin
// connection after migrating; `tessera migrate` fails if it finds anything.
func Audit(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, auditSQL)
	if err != nil {
		return nil, fmt.Errorf("audit database access: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("audit database access: %w", err)
	}
	return out, nil
}
