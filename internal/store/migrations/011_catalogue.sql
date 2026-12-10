-- Catalogue sync (M2.1). A library records when it was last read, and in full.
alter table library add column synced_at timestamptz;
alter table library add column full_synced_at timestamptz;

-- The parents of an item are known by Jellyfin id before they are rows, and a
-- digest of its files says whether they need writing again.
alter table media_item add column series_item_id text;
alter table media_item add column season_item_id text;
alter table media_item add column album_item_id text;
alter table media_item add column artist_item_id text;
alter table media_item add column files_digest bytea;
