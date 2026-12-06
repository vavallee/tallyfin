-- Ingest (M1.8). A stream whose decision Jellyfin did not report has none.
alter table play_stream alter column decision drop not null;

-- What a worker resumes from: the state of the play rules, which holds more than
-- the play rows do (plays held after a stale close, check-ins, the last
-- document of each play). It is written with the plays, in one transaction.
create table ingest_state (
	server_id  bigint primary key references server on delete cascade,
	state      json not null,
	updated_at timestamptz not null default now()
);

-- A server's connection, each time it entered a state other than connecting.
create table ingest_connection (
	id          bigint generated always as identity primary key,
	server_id   bigint not null references server on delete cascade,
	occurred_at timestamptz not null,
	status      text not null check (status in
		('subscribed', 'degraded', 'down', 'backoff', 'upgrading', 'restarting', 'credential_rejected')),
	outcome     text
);
create index ingest_connection_server on ingest_connection (server_id, occurred_at);
