-- A library a server no longer lists is kept and marked, as a user is.
alter table library add column deleted_at timestamptz;
