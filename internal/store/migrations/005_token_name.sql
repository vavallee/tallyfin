-- A revoked token keeps its row, and its name may be used again.
alter table api_token drop constraint api_token_account_id_name_key;
create unique index api_token_live_name on api_token (account_id, name) where revoked_at is null;
