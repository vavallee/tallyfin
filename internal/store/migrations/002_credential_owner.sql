-- A credential's ciphertext is bound to the upstream that uses it, so it has at
-- most one.
create unique index upstream_credential on upstream (credential_id);
