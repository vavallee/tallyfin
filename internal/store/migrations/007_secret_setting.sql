-- Secret settings are kept apart from the others, encrypted under the keyring,
-- so that the read-only role can be refused them.
create table setting_secret (
	key        text primary key,
	key_id     text not null,
	ciphertext bytea not null,
	updated_at timestamptz not null default now()
);
