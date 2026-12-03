-- Idle expiry is derived from last_seen_at, so that a session read writes only
-- that column (docs/ROADMAP.md M0.9).
alter table session drop column idle_expires_at;
-- Counts password changes, not rehashes: what was decided on one password is
-- not carried out against another.
alter table identity add column password_version bigint not null default 0;
