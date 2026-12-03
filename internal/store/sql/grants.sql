-- Applied after every migration run. Does nothing in a single-role database,
-- where the roles of roles.sql do not exist.
do $$
declare
	target text := current_schema();
begin
	if exists (select 1 from pg_roles where rolname = 'tallyfin_app') then
		execute format('grant usage on schema %I to tallyfin_app', target);
		execute format('grant select, insert, update, delete on all tables in schema %I to tallyfin_app', target);
		execute format('grant usage, select on all sequences in schema %I to tallyfin_app', target);
		execute format('revoke truncate, references, trigger on all tables in schema %I from tallyfin_app', target);
		-- The audit log is append-only for the application (C16).
		revoke update, delete on audit_event from tallyfin_app;
		-- Old events are purged only through these (migration 006).
		execute format('grant execute on function %I.audit_purge(timestamptz, integer) to tallyfin_app', target);
		execute format('grant execute on function %I.audit_forget_addresses(timestamptz, boolean, integer) to tallyfin_app', target);
		revoke insert, update, delete on schema_migrations from tallyfin_app;
	end if;
	if exists (select 1 from pg_roles where rolname = 'tallyfin_ro') then
		execute format('grant usage on schema %I to tallyfin_ro', target);
		execute format('grant select on all tables in schema %I to tallyfin_ro', target);
		revoke select on credential, identity, session, api_token, newsletter, setting_secret from tallyfin_ro;
	end if;
end
$$;
