-- The application role may not update or delete audit_event (C16), yet old
-- events must be purged and their addresses cut (THREAT_MODEL.md section 8).
-- These two functions run as the schema owner and refuse recent events, so a
-- compromised application cannot erase what it has just done.
do $do$
declare
	target text := current_schema();
begin
	execute format($f$
		create function %1$I.audit_purge(cutoff timestamptz, batch integer) returns bigint
		language plpgsql security definer set search_path = pg_catalog, pg_temp as $body$
		declare changed bigint;
		begin
			if cutoff is null or cutoff > now() - interval '29 days' then
				raise exception 'audit_purge removes only events older than 29 days'
					using errcode = 'insufficient_privilege';
			end if;
			delete from %1$I.audit_event where id in
				(select id from %1$I.audit_event where occurred_at < cutoff order by occurred_at limit batch);
			get diagnostics changed = row_count;
			return changed;
		end
		$body$
	$f$, target);

	execute format($f$
		create function %1$I.audit_forget_addresses(cutoff timestamptz, keep_prefix boolean, batch integer) returns bigint
		language plpgsql security definer set search_path = pg_catalog, pg_temp as $body$
		declare changed bigint;
		begin
			if cutoff is null or cutoff > now() - interval '6 days' then
				raise exception 'audit_forget_addresses changes only events older than 6 days'
					using errcode = 'insufficient_privilege';
			end if;
			update %1$I.audit_event set
				address = case when keep_prefix then
					host(network(set_masklen(address, case family(address) when 4 then 24 else 48 end)))::inet end,
				address_truncated_at = now()
			where id in (select id from %1$I.audit_event
				where occurred_at < cutoff and address is not null
					and (address_truncated_at is null or keep_prefix is not true)
				order by occurred_at limit batch);
			get diagnostics changed = row_count;
			return changed;
		end
		$body$
	$f$, target);

	execute format('revoke execute on function %1$I.audit_purge(timestamptz, integer) from public', target);
	execute format('revoke execute on function %1$I.audit_forget_addresses(timestamptz, boolean, integer) from public', target);
end
$do$;
