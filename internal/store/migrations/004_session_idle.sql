-- Idle expiry is derived from last_seen_at, so that a session read writes only
-- that column (docs/ROADMAP.md M0.9).
alter table session drop column idle_expires_at;
