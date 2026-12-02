-- Schema v1: every entity of docs/ARCHITECTURE.md section 4 and the job tables
-- of section 6. Secrets are stored only as ciphertext or as a keyed hash.

-- 4.1 Upstreams, servers, identities ----------------------------------------

create table credential (
	id         bigint generated always as identity primary key,
	type       text not null,
	key_id     text not null,
	ciphertext bytea not null,
	created_at timestamptz not null default now(),
	updated_at timestamptz not null default now()
);

create table upstream (
	id             bigint generated always as identity primary key,
	kind           text not null,
	base_url       text not null,
	address_policy text not null default 'public' check (address_policy in ('operator-service', 'public')),
	policy         jsonb not null default '{}', -- overrides of the kind's defaults
	credential_id  bigint references credential,
	created_at     timestamptz not null default now(),
	updated_at     timestamptz not null default now()
);

create table upstream_state (
	upstream_id bigint primary key references upstream on delete cascade,
	outcome     text,
	hold_until  timestamptz,
	breaker     jsonb not null default '{}',
	quota       jsonb not null default '{}',
	updated_at  timestamptz not null default now()
);

create table server (
	id                 bigint generated always as identity primary key,
	upstream_id        bigint not null unique references upstream,
	name               text not null,
	jellyfin_system_id text not null unique,
	version            text,
	deep_link_url      text,
	thresholds         jsonb not null default '{}',
	network_subnets    jsonb not null default '[]',
	created_at         timestamptz not null default now()
);

create table person (
	id           bigint generated always as identity primary key,
	display_name text not null
);

create table jellyfin_user (
	id               bigint generated always as identity primary key,
	server_id        bigint not null references server on delete cascade,
	jellyfin_user_id text not null,
	person_id        bigint references person on delete set null,
	name             text not null,
	friendly_name    text,
	avatar_tag       text,
	is_admin         boolean not null default false,
	disabled         boolean not null default false,
	all_libraries    boolean not null default false,
	keep_history     boolean not null default true,
	excluded         boolean not null default false,
	archived_at      timestamptz,
	deleted_at       timestamptz,
	unique (server_id, jellyfin_user_id)
);

create table account (
	id           bigint generated always as identity primary key,
	role         text not null check (role in ('admin', 'viewer', 'user')),
	is_owner     boolean not null default false,
	display_name text not null,
	disabled     boolean not null default false,
	preferences  jsonb not null default '{}',
	created_at   timestamptz not null default now(),
	check (not is_owner or role = 'admin')
);
create unique index account_one_owner on account (is_owner) where is_owner;

-- The data scope of a 'user' account (B31): join play.user_id to this.
create table account_jellyfin_user (
	account_id bigint not null references account on delete cascade,
	user_id    bigint not null references jellyfin_user on delete cascade,
	primary key (account_id, user_id)
);

create table identity (
	id            bigint generated always as identity primary key,
	account_id    bigint not null references account on delete cascade,
	provider      text not null,
	subject       text not null,
	password_hash text,
	unique (provider, subject),
	check (password_hash is null or provider = 'local')
);

create table session (
	id                   bigint generated always as identity primary key,
	token_hmac           bytea not null unique,
	key_id               text not null,
	account_id           bigint not null references account on delete cascade,
	address              inet,
	address_truncated_at timestamptz,
	created_at           timestamptz not null default now(),
	last_seen_at         timestamptz not null default now(),
	idle_expires_at      timestamptz not null,
	expires_at           timestamptz not null,
	revoked_at           timestamptz
);
create index session_account on session (account_id);

create table api_token (
	id                bigint generated always as identity primary key,
	public_id         text not null unique,
	secret_hmac       bytea not null,
	key_id            text not null,
	account_id        bigint not null references account on delete cascade,
	name              text not null,
	scopes            text[] not null,
	created_at        timestamptz not null default now(),
	expires_at        timestamptz,
	last_used_at      timestamptz,
	last_used_address inet,
	revoked_at        timestamptz,
	unique (account_id, name)
);

-- No foreign keys: a row outlives the account, token or object it names.
create table audit_event (
	id                   bigint generated always as identity primary key,
	occurred_at          timestamptz not null default now(),
	account_id           bigint,
	token_id             bigint,
	auth_method          text,
	address              inet,
	address_truncated_at timestamptz,
	action               text not null,
	target               text,
	outcome              text not null,
	request_id           text
);
create index audit_event_occurred on audit_event (occurred_at);

-- 4.2 Catalogue --------------------------------------------------------------

create table library (
	id               bigint generated always as identity primary key,
	server_id        bigint not null references server on delete cascade,
	jellyfin_item_id text not null,
	name             text not null,
	collection_type  text,
	keep_history     boolean not null default true,
	excluded         boolean not null default false,
	archived_at      timestamptz,
	unique (server_id, jellyfin_item_id)
);

-- Libraries a user may open, from Policy.EnabledFolders.
create table jellyfin_user_library (
	user_id    bigint not null references jellyfin_user on delete cascade,
	library_id bigint not null references library on delete cascade,
	primary key (user_id, library_id)
);

create table media_item (
	id                bigint generated always as identity primary key,
	server_id         bigint not null references server on delete cascade,
	library_id        bigint references library on delete set null,
	jellyfin_item_id  text not null,
	kind              text not null,
	name              text not null,
	original_title    text,
	series_id         bigint references media_item on delete set null,
	season_id         bigint references media_item on delete set null,
	album_id          bigint references media_item on delete set null,
	artist_id         bigint references media_item on delete set null,
	index_number      integer,
	parent_index      integer,
	runtime_ticks     bigint,
	production_year   integer,
	provider_ids      jsonb not null default '{}',
	path              text, -- admin-only
	date_created      timestamptz,
	last_seen_at      timestamptz not null default now(),
	removed_at        timestamptz,
	superseded_by     bigint references media_item on delete set null,
	unique (server_id, jellyfin_item_id)
);
create index media_item_library on media_item (library_id);
create index media_item_series on media_item (series_id);

create table media_source (
	id                 bigint generated always as identity primary key,
	media_item_id      bigint not null references media_item on delete cascade,
	jellyfin_source_id text not null,
	container          text,
	size_bytes         bigint,
	bitrate            bigint,
	unique (media_item_id, jellyfin_source_id)
);

create table media_stream (
	id              bigint generated always as identity primary key,
	media_source_id bigint not null references media_source on delete cascade,
	stream_index    integer not null,
	type            text not null,
	codec           text,
	profile         text,
	language        text,
	channels        integer,
	channel_layout  text,
	bitrate         bigint,
	width           integer,
	height          integer,
	frame_rate      real,
	bit_depth       integer,
	range_type      text,
	spatial_format  text,
	is_forced       boolean not null default false,
	is_default      boolean not null default false,
	is_external     boolean not null default false,
	unique (media_source_id, stream_index)
);

-- 4.3 Plays ------------------------------------------------------------------

create table play (
	id                    uuid primary key default gen_random_uuid(),
	server_id             bigint not null references server,
	user_id               bigint not null references jellyfin_user,
	jellyfin_session_id   text,
	media_item_id         bigint references media_item on delete set null,
	jellyfin_item_id      text not null,
	title                 text not null, -- snapshot, readable after removal
	title_snapshot        jsonb not null default '{}',
	media_source_id       text,
	class                 text,
	client                text,
	client_version        text,
	device_name           text,
	device_id             text,
	device_type           text,
	remote_address        inet,
	address_truncated_at  timestamptz,
	network_class         text,
	started_at            timestamptz not null,
	stopped_at            timestamptz,
	last_observed_at      timestamptz not null,
	last_checkin_at       timestamptz,
	play_ms               bigint not null default 0 check (play_ms >= 0),
	paused_ms             bigint not null default 0 check (paused_ms >= 0),
	unobserved_ms         bigint not null default 0 check (unobserved_ms >= 0),
	pause_count           integer not null default 0,
	start_position_ticks  bigint,
	final_position_ticks  bigint,
	max_position_ticks    bigint,
	runtime_ticks         bigint,
	watched               boolean not null default false,
	percent               real,
	watched_rule          jsonb,
	initial_play_method   text,
	state                 text not null default 'open' check (state in ('open', 'closed')),
	end_reason            text,
	counted               boolean not null default true,
	group_id              uuid,
	is_initial            boolean not null default false,
	live_channel          text,
	live_program          text,
	source                text not null check (source = 'live' or source like 'import:%')
);
create index play_user_started on play (user_id, started_at desc);
create index play_server_started on play (server_id, started_at desc);
create index play_item on play (media_item_id);
create index play_group on play (group_id);
create index play_open on play (server_id) where state = 'open';

create table play_stream (
	id                bigint generated always as identity primary key,
	play_id           uuid not null references play on delete cascade,
	kind              text not null check (kind in ('video', 'audio', 'subtitle')),
	segment           integer not null,
	valid_from        timestamptz not null,
	valid_to          timestamptz,
	source            jsonb not null default '{}', -- the file's stream
	decision          text not null check (decision in ('direct_play', 'copy', 'transcode', 'burn_in', 'external', 'none')),
	delivered         jsonb not null default '{}', -- what the client received
	transcode_reasons text[] not null default '{}',
	hardware          text,
	derived           jsonb not null default '{}',
	unique (play_id, kind, segment)
);

create table stream_change (
	id             bigint generated always as identity primary key,
	play_id        uuid not null references play on delete cascade,
	changed_at     timestamptz not null,
	position_ticks bigint,
	changes        jsonb not null,
	cause          text not null check (cause in ('play_method', 'audio_track', 'subtitle_track', 'media_source', 'transcode', 'rejoin'))
);
create index stream_change_play on stream_change (play_id);

create table play_participant (
	play_id uuid not null references play on delete cascade,
	user_id bigint not null references jellyfin_user on delete cascade,
	primary key (play_id, user_id)
);

create table raw_payload (
	id           bigint generated always as identity primary key,
	server_id    bigint not null references server on delete cascade,
	received_at  timestamptz not null default now(),
	source       text not null check (source in ('ws', 'poll', 'import')),
	message_type text not null,
	session_id   text,
	play_id      uuid references play on delete cascade,
	document     jsonb not null,
	payload_hash bytea not null,
	unique (server_id, payload_hash)
);
create index raw_payload_received on raw_payload (received_at);
create index raw_payload_play on raw_payload (play_id);

-- 4.4 Notifications, newsletters, exports, settings --------------------------

create table notification_agent (
	id          bigint generated always as identity primary key,
	type        text not null,
	name        text not null,
	upstream_id bigint references upstream,
	config      jsonb not null default '{}' -- non-secret only
);

create table notification_rule (
	id              bigint generated always as identity primary key,
	agent_id        bigint not null references notification_agent on delete cascade,
	triggers        text[] not null,
	conditions      jsonb not null default '[]',
	condition_logic text,
	templates       jsonb not null default '{}',
	filters         jsonb not null default '{}',
	enabled         boolean not null default true
);

create table notification_event (
	id            bigint generated always as identity primary key,
	trigger_name  text not null,
	server_id     bigint references server on delete cascade,
	play_id       uuid references play on delete cascade,
	media_item_id bigint references media_item on delete set null,
	occurred_at   timestamptz not null default now(),
	parameters    jsonb not null default '{}'
);

create table notification_delivery (
	id              bigint generated always as identity primary key,
	event_id        bigint not null references notification_event on delete cascade,
	rule_id         bigint not null references notification_rule on delete cascade,
	status          text not null check (status in ('queued', 'sent', 'failed', 'suppressed')),
	attempts        integer not null default 0,
	next_attempt_at timestamptz,
	outcome         text,
	subject         text,
	body            text,
	body_purged_at  timestamptz,
	created_at      timestamptz not null default now()
);

create table recently_added_pending (
	server_id        bigint not null references server on delete cascade,
	jellyfin_item_id text not null,
	first_seen_at    timestamptz not null default now(),
	group_key        text not null,
	primary key (server_id, jellyfin_item_id)
);

create table newsletter (
	id            bigint generated always as identity primary key,
	type          text not null,
	schedule      text not null,
	time_frame    jsonb not null default '{}',
	libraries     bigint[] not null default '{}',
	options       jsonb not null default '{}',
	delivery      jsonb not null default '{}',
	recipients    text[] not null default '{}',
	hosted_id     text unique,
	auth_mode     text not null default 'none',
	password_hash text
);

create table newsletter_issue (
	id            bigint generated always as identity primary key,
	newsletter_id bigint not null references newsletter on delete cascade,
	period_start  timestamptz not null,
	period_end    timestamptz not null,
	html          text,
	public_uuid   uuid not null unique default gen_random_uuid(),
	status        text not null,
	sent_at       timestamptz
);

create table export (
	id         bigint generated always as identity primary key,
	account_id bigint not null references account on delete cascade,
	scope      jsonb not null,
	format     text not null,
	status     text not null,
	file_path  text,
	created_at timestamptz not null default now(),
	expires_at timestamptz not null
);

create table import_run (
	id          bigint generated always as identity primary key,
	kind        text not null,
	status      text not null,
	counts      jsonb not null default '{}',
	errors      jsonb not null default '[]', -- redacted
	started_at  timestamptz not null default now(),
	finished_at timestamptz
);

create table setting (
	key        text primary key,
	value      jsonb not null,
	updated_at timestamptz not null default now()
);

-- 6 Jobs ---------------------------------------------------------------------

create table job (
	id           bigint generated always as identity primary key,
	kind         text not null,
	dedupe_key   text,
	payload      jsonb not null default '{}', -- no secrets
	status       text not null default 'queued' check (status in ('queued', 'running', 'done', 'failed', 'dead')),
	run_after    timestamptz not null default now(),
	attempts     integer not null default 0,
	max_attempts integer not null default 1,
	backoff      jsonb not null default '{}',
	lease_owner  text,
	lease_until  timestamptz,
	last_error   text,
	created_at   timestamptz not null default now()
);
create unique index job_dedupe_active on job (kind, dedupe_key) where status in ('queued', 'running');
create index job_claim on job (run_after) where status = 'queued';

create table schedule (
	kind     text primary key,
	last_run timestamptz,
	next_run timestamptz not null
);
