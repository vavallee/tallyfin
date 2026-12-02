-- What else is kept about an upstream (docs/ARCHITECTURE.md 2.5).
alter table upstream_state
	add column last_success_at timestamptz,
	add column last_failure_at timestamptz,
	add column hold_cause      text,
	add column credential_mac  bytea; -- the credential a hold and quota belong to
