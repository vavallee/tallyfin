-- What onboarding keeps about a server, and how this install names itself to
-- one (docs/ARCHITECTURE.md 2.7).
alter table server
	add column server_name      text not null default '',
	add column plaintext_public boolean not null default false,
	add column updated_at       timestamptz not null default now();

create table installation (
	only_one boolean primary key default true check (only_one),
	id       uuid not null default gen_random_uuid()
);
insert into installation default values;
