-- The optional three-role profile (docs/ARCHITECTURE.md 6.4). Run once, as a
-- superuser, in the tallyfin database; then give each role a password.
--
--   tallyfin_owner  runs `tallyfin migrate`; the only role that changes schema
--   tallyfin_app    runs the service; cannot change schema or the audit log
--   tallyfin_ro     reads data, but not credentials, sessions or tokens
--
-- Table privileges are applied by every migration run (grants.sql).
do $$
declare
	name text;
begin
	foreach name in array array['tallyfin_owner', 'tallyfin_app', 'tallyfin_ro'] loop
		if not exists (select 1 from pg_roles where rolname = name) then
			execute format('create role %I login', name);
		end if;
	end loop;
end
$$;

grant usage, create on schema public to tallyfin_owner;
grant usage on schema public to tallyfin_app, tallyfin_ro;
alter role tallyfin_app set statement_timeout = '30s';
alter role tallyfin_ro set statement_timeout = '30s';
