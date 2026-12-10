package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/vavallee/tallyfin/internal/catalogue"
)

// matches pairs each removed item that has plays with the items that could be
// it, of server $1 or of every server when $1 is null.
//
// Items match on kind and numbers and then on provider ids: one in common that
// names the item itself, not a collection or album it is part of, and none in
// conflict. Without provider ids the file name, title and series have to be the
// same. Among several, those with the same file name are preferred.
const matches = `with orphan as (
	select * from media_item o
	where ($1::bigint is null or o.server_id = $1) and o.removed_at is not null and o.superseded_by is null
		and exists (select 1 from play p where p.media_item_id = o.id)
), candidate as (
	select o.id as old, n.id as new,
		coalesce(regexp_replace(o.path, '^.*[/\\]', '') = regexp_replace(n.path, '^.*[/\\]', ''), false) as same_file
	from orphan o
	join media_item n on n.server_id = o.server_id and n.kind = o.kind and n.removed_at is null
		and n.index_number is not distinct from o.index_number and n.parent_index is not distinct from o.parent_index
	where case when o.provider_ids <> '{}' then
		exists (select 1 from jsonb_each_text(o.provider_ids) k where n.provider_ids ->> k.key = k.value
			and k.key not in ('TmdbCollection', 'MusicBrainzAlbum', 'MusicBrainzAlbumArtist', 'MusicBrainzArtist',
				'MusicBrainzReleaseGroup'))
		and not exists (select 1 from jsonb_each_text(o.provider_ids) k where n.provider_ids ->> k.key <> k.value)
	else
		regexp_replace(o.path, '^.*[/\\]', '') = regexp_replace(n.path, '^.*[/\\]', '') and n.name = o.name
		and (select s.name from media_item s where s.server_id = n.server_id and s.jellyfin_item_id = n.series_item_id)
			is not distinct from
			(select s.name from media_item s where s.server_id = o.server_id and s.jellyfin_item_id = o.series_item_id)
	end
), best as (
	select old, new from (select *, bool_or(same_file) over (partition by old) as any_same from candidate) c
	where same_file or not any_same
)`

// ambiguousLimit bounds the list an administrator is shown.
const ambiguousLimit = 100

// Relink implements catalogue.Store.
func (c *Catalogue) Relink(ctx context.Context, serverID int64) error {
	return pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, matches+`
			update media_item o set superseded_by = one.new
			from (select old, min(new) as new from best group by old having count(*) = 1) one
			where o.id = one.old`, serverID); err != nil {
			return err
		}
		// An open play is still written by its worker; it is moved once closed.
		_, err := tx.Exec(ctx, `update play p set media_item_id = n.id, jellyfin_item_id = n.jellyfin_item_id
			from media_item o join media_item n on n.id = o.superseded_by
			where p.media_item_id = o.id and o.server_id = $1 and p.state = 'closed'`, serverID)
		return err
	})
}

// Ambiguous implements catalogue.Store.
func (c *Catalogue) Ambiguous(ctx context.Context) ([]catalogue.Ambiguity, error) {
	rows, err := c.pool.Query(ctx, matches+`,
		several as (select old from best group by old having count(*) > 1 order by old limit $2)
		select o.server_id, o.id, o.jellyfin_item_id, o.name, coalesce(o.path, ''), o.kind,
			(select count(*) from play p where p.media_item_id = o.id),
			n.id, n.jellyfin_item_id, n.name, coalesce(n.path, '')
		from several join best using (old) join media_item o on o.id = old join media_item n on n.id = best.new
		order by o.id, n.id`, nil, ambiguousLimit)
	if err != nil {
		return nil, err
	}
	var out []catalogue.Ambiguity
	var one catalogue.Ambiguity
	var candidate catalogue.Match
	_, err = pgx.ForEachRow(rows, []any{
		&one.Server, &one.Item.ID, &one.Item.ItemID, &one.Item.Name, &one.Item.Path, &one.Kind, &one.Plays,
		&candidate.ID, &candidate.ItemID, &candidate.Name, &candidate.Path,
	}, func() error {
		if len(out) == 0 || out[len(out)-1].Item.ID != one.Item.ID {
			out = append(out, one)
		}
		last := &out[len(out)-1]
		last.Candidates = append(last.Candidates, candidate)
		return nil
	})
	return out, err
}
