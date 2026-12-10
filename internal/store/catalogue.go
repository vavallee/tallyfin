package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

// Catalogue stores the items of the libraries.
type Catalogue struct{ pool *pgxpool.Pool }

var _ catalogue.Store = (*Catalogue)(nil)

// NewCatalogue returns the store.
func NewCatalogue(pool *pgxpool.Pool) *Catalogue { return &Catalogue{pool} }

// Libraries implements catalogue.Store.
func (c *Catalogue) Libraries(ctx context.Context, serverID int64) ([]catalogue.Library, error) {
	rows, err := c.pool.Query(ctx, `select id, jellyfin_item_id, synced_at, full_synced_at from library
		where server_id = $1 and deleted_at is null order by id`, serverID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (catalogue.Library, error) {
		var l catalogue.Library
		var synced, full *time.Time
		err := row.Scan(&l.ID, &l.ItemID, &synced, &full)
		if synced != nil && full != nil {
			l.Synced, l.FullSynced = *synced, *full
		}
		return l, err
	})
}

// ServerOf implements catalogue.Store.
func (c *Catalogue) ServerOf(ctx context.Context, libraryID int64) (int64, error) {
	var serverID int64
	err := c.pool.QueryRow(ctx, `select server_id from library where id = $1 and deleted_at is null`, libraryID).Scan(&serverID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, catalogue.ErrNotFound
	}
	return serverID, err
}

// Save implements catalogue.Store.
func (c *Catalogue) Save(ctx context.Context, page catalogue.Page) error {
	return pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		for _, item := range page.Items {
			if err := saveItem(ctx, tx, page, item); err != nil {
				return err
			}
		}
		return nil
	})
}

// text is what PostgreSQL can hold of a string: it has no NUL byte.
func text(s string) string { return strings.ReplaceAll(s, "\x00", "") }

func saveItem(ctx context.Context, tx pgx.Tx, page catalogue.Page, item jellyfin.Item) error {
	providers := map[string]string{}
	for name, id := range item.ProviderIDs {
		providers[text(name)] = text(id)
	}
	artist := ""
	if len(item.AlbumArtists) > 0 {
		artist = item.AlbumArtists[0].ID
	}
	var id int64
	err := tx.QueryRow(ctx, `insert into media_item (server_id, library_id, jellyfin_item_id, kind, name, original_title,
			index_number, parent_index, runtime_ticks, production_year, provider_ids, path, date_created, last_seen_at,
			series_item_id, season_item_id, album_item_id, artist_item_id)
		values ($1, $2, $3, $4, $5, nullif($6, ''), $7, $8, nullif($9::bigint, 0), nullif($10::int, 0), $11,
			nullif($12, ''), $13, $14, nullif($15, ''), nullif($16, ''), nullif($17, ''), nullif($18, ''))
		on conflict (server_id, jellyfin_item_id) do update set
			library_id = excluded.library_id, kind = excluded.kind, name = excluded.name,
			original_title = excluded.original_title, index_number = excluded.index_number,
			parent_index = excluded.parent_index, runtime_ticks = excluded.runtime_ticks,
			production_year = excluded.production_year, provider_ids = excluded.provider_ids, path = excluded.path,
			date_created = excluded.date_created, last_seen_at = excluded.last_seen_at, removed_at = null,
			superseded_by = null,
			series_item_id = excluded.series_item_id, season_item_id = excluded.season_item_id,
			album_item_id = excluded.album_item_id, artist_item_id = excluded.artist_item_id
		returning id`,
		page.Server, page.Library, item.ID, text(item.Type), text(item.Name), text(item.OriginalTitle),
		item.IndexNumber, item.ParentIndexNumber, item.RunTimeTicks, item.ProductionYear, providers,
		text(item.Path), nullableTime(item.DateCreated), page.Seen,
		text(item.SeriesID), text(item.SeasonID), text(item.AlbumID), text(artist)).Scan(&id)
	if err != nil {
		return err
	}
	return saveFiles(ctx, tx, id, item.MediaSources, page.Rewrite)
}

// saveFiles writes the sources and tracks of an item when they differ from
// those held.
func saveFiles(ctx context.Context, tx pgx.Tx, itemID int64, sources []jellyfin.MediaSource, rewrite bool) error {
	document, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(document)
	changed, err := tx.Exec(ctx, `update media_item set files_digest = $2
		where id = $1 and ($3 or files_digest is distinct from $2)`, itemID, digest[:], rewrite)
	if err != nil || changed.RowsAffected() == 0 {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from media_source where media_item_id = $1`, itemID); err != nil {
		return err
	}
	for _, source := range sources {
		if err := saveSource(ctx, tx, itemID, source); err != nil {
			return err
		}
	}
	return nil
}

func saveSource(ctx context.Context, tx pgx.Tx, itemID int64, source jellyfin.MediaSource) error {
	var id int64
	err := tx.QueryRow(ctx, `insert into media_source (media_item_id, jellyfin_source_id, container, size_bytes, bitrate)
		values ($1, $2, nullif($3, ''), nullif($4::bigint, 0), nullif($5::bigint, 0))
		on conflict do nothing returning id`,
		itemID, text(source.ID), text(source.Container), source.Size, source.Bitrate).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // the same source listed twice
	}
	if err != nil {
		return err
	}
	for _, s := range source.MediaStreams {
		_, err := tx.Exec(ctx, `insert into media_stream (media_source_id, stream_index, type, codec, profile, language,
				channels, channel_layout, bitrate, width, height, frame_rate, bit_depth, range_type, spatial_format,
				is_forced, is_default, is_external)
			values ($1, $2, $3, nullif($4, ''), nullif($5, ''), nullif($6, ''), nullif($7::int, 0), nullif($8, ''),
				nullif($9::bigint, 0), nullif($10::int, 0), nullif($11::int, 0), nullif($12::real, 0),
				nullif($13::int, 0), nullif($14, ''), nullif($15, ''), $16, $17, $18)
			on conflict do nothing`,
			id, s.Index, text(s.Type), text(s.Codec), text(s.Profile), text(s.Language), s.Channels,
			text(s.ChannelLayout), s.BitRate, s.Width, s.Height, s.AverageFrameRate, s.BitDepth,
			text(s.VideoRangeType), text(s.AudioSpatialFormat), s.IsForced, s.IsDefault, s.IsExternal)
		if err != nil {
			return err
		}
	}
	return nil
}

// Completed implements catalogue.Store.
func (c *Catalogue) Completed(ctx context.Context, libraryID int64, started time.Time, full bool) error {
	return pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update library set synced_at = $2,
			full_synced_at = case when $3 then $2 else full_synced_at end where id = $1`, libraryID, started, full); err != nil {
			return err
		}
		if !full {
			return nil
		}
		_, err := tx.Exec(ctx, `update media_item set removed_at = now()
			where library_id = $1 and removed_at is null and last_seen_at < $2`, libraryID, started)
		return err
	})
}

// links join what was stored in whatever order it came.
var links = []string{
	`update media_item c set series_id = p.id from media_item p
		where c.server_id = $1 and p.server_id = $1 and p.jellyfin_item_id = c.series_item_id and c.series_id is distinct from p.id`,
	`update media_item c set season_id = p.id from media_item p
		where c.server_id = $1 and p.server_id = $1 and p.jellyfin_item_id = c.season_item_id and c.season_id is distinct from p.id`,
	`update media_item c set album_id = p.id from media_item p
		where c.server_id = $1 and p.server_id = $1 and p.jellyfin_item_id = c.album_item_id and c.album_id is distinct from p.id`,
	`update media_item c set artist_id = p.id from media_item p
		where c.server_id = $1 and p.server_id = $1 and p.jellyfin_item_id = c.artist_item_id and c.artist_id is distinct from p.id`,
	`update media_item i set removed_at = now() from library l
		where i.server_id = $1 and l.id = i.library_id and l.deleted_at is not null and i.removed_at is null`,
	`update play p set media_item_id = i.id from media_item i
		where p.server_id = $1 and i.server_id = $1 and p.media_item_id is null and i.jellyfin_item_id = p.jellyfin_item_id`,
}

// Link implements catalogue.Store.
func (c *Catalogue) Link(ctx context.Context, serverID int64) error {
	return pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		for _, statement := range links {
			if _, err := tx.Exec(ctx, statement, serverID); err != nil {
				return err
			}
		}
		return nil
	})
}
