package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vavallee/tallyfin/internal/domain/stats"
	"github.com/vavallee/tallyfin/internal/history"
	"github.com/vavallee/tallyfin/internal/statistics"
)

// groupOf is what one play is counted as: its group, or itself.
func groupOf(q history.Query) string {
	if q.Grouping {
		return "coalesce(p.group_id, p.id)"
	}
	return "p.id"
}

// arg adds an argument that is not a condition, and returns its placeholder.
func (c *conditions) arg(value any) string {
	c.args = append(c.args, value)
	return "$" + strconv.Itoa(len(c.args))
}

type ranking struct{ class, server, key, name string }

const (
	showKey   = `coalesce(m.series_item_id, p.title_snapshot ->> 'seriesName')`
	artistKey = `coalesce(m.artist_item_id, p.title_snapshot ->> 'albumArtist')`
)

// rankings are the SQL of each thing plays can be ranked by.
var rankings = map[statistics.Dimension]ranking{
	statistics.Movie: {"movie", "p.server_id", "p.jellyfin_item_id", "p.title"},
	statistics.Show: {
		"episode", "p.server_id", showKey, `coalesce(p.title_snapshot ->> 'seriesName', p.title)`,
	},
	statistics.Artist:  {"track", "p.server_id", artistKey, `coalesce(p.title_snapshot ->> 'albumArtist', ` + artistKey + `)`},
	statistics.Library: {"", "0", "m.library_id::text", "l.name"},
	statistics.User:    {"", "0", "p.user_id::text", "coalesce(u.friendly_name, u.name)"},
	statistics.Client:  {"", "0", "p.client", "p.client"},
	statistics.Player:  {"", "0", "p.device_name", "p.device_name"},
}

var rankOrders = map[statistics.Order]string{
	statistics.ByPlays:    "plays desc, ms desc",
	statistics.ByDuration: "ms desc, plays desc",
	statistics.ByUsers:    "users desc, plays desc",
}

// Ranked implements the statistics port.
func (h *History) Ranked(
	ctx context.Context, q history.Query, by statistics.Dimension, order statistics.Order, split bool, limit int,
) ([]statistics.Rank, error) {
	r, known := rankings[by]
	if !known || rankOrders[order] == "" {
		return nil, fmt.Errorf("cannot rank by %q and %q", by, order)
	}
	where := filtered(q)
	if r.class != "" {
		where.add("p.class = ?", r.class)
	}
	decision := "''"
	if split {
		decision = decisionOf
	}
	rows, err := h.pool.Query(ctx, `select server, key, max(name), count(distinct g) as plays,
			coalesce(sum(ms), 0)::bigint as ms, count(distinct user_id) as users, max(started_at),
			count(distinct g) filter (where d = 'direct_play'), count(distinct g) filter (where d = 'copy'),
			count(distinct g) filter (where d = 'transcode')
		from (select `+r.server+`::bigint as server, `+r.key+` as key, `+r.name+` as name, `+groupOf(q)+` as g,
				p.play_ms as ms, p.user_id, p.started_at, `+decision+` as d`+playsFrom+where.clause()+`) x
		where key is not null
		group by server, key
		order by `+rankOrders[order]+`, key, server
		limit `+where.arg(limit), where.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (statistics.Rank, error) {
		var out statistics.Rank
		var direct, copied, transcoded int
		err := row.Scan(&out.Server, &out.ID, &out.Name, &out.Plays, &out.DurationMs, &out.Users, &out.LastPlayed,
			&direct, &copied, &transcoded)
		if split {
			out.Split = map[string]int{"direct_play": direct, "copy": copied, "transcode": transcoded}
		}
		return out, err
	})
}

// LastWatched implements the history port: the latest films and episodes
// watched to the end (L9).
func (h *History) LastWatched(ctx context.Context, q history.Query, limit int) ([]statistics.Watched, error) {
	where := filtered(q)
	where.add("p.watched and p.class in ('movie', 'episode')")
	rows, err := h.pool.Query(ctx, `select p.server_id, p.jellyfin_item_id, p.title,
			coalesce(u.friendly_name, u.name), coalesce(p.title_snapshot ->> 'seriesName', ''), p.started_at`+
		playsFrom+where.clause()+` order by p.started_at desc, p.id limit `+where.arg(limit), where.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (statistics.Watched, error) {
		var w statistics.Watched
		return w, row.Scan(&w.Server, &w.ItemID, &w.Name, &w.User, &w.Series, &w.At)
	})
}

// seriesLabels are the SQL of each bucket's label, as stats.Labels writes them.
var seriesLabels = map[stats.Bucket]string{
	stats.Day: "YYYY-MM-DD", stats.Month: "YYYY-MM", stats.Hour: "HH24", stats.Weekday: "FMday",
}

var seriesNames = map[statistics.Dimension]string{
	statistics.MediaType: "coalesce(p.class, 'video')", statistics.Decision: decisionOf,
}

// Series implements the statistics port. Buckets are read off the clock of
// the time zone (L18).
func (h *History) Series(
	ctx context.Context, q history.Query, bucket stats.Bucket, by statistics.Dimension, zone string,
) ([]statistics.Point, error) {
	format, name := seriesLabels[bucket], seriesNames[by]
	if format == "" || name == "" {
		return nil, fmt.Errorf("cannot count by %q and %q", bucket, by)
	}
	where := filtered(q)
	label := "to_char(p.started_at at time zone " + where.arg(zone) + ", '" + format + "')"
	rows, err := h.pool.Query(ctx, `select label, name, count(distinct g), coalesce(sum(ms), 0)::bigint
		from (select `+label+` as label, `+name+` as name, `+groupOf(q)+` as g, p.play_ms as ms`+
		playsFrom+where.clause()+`) x
		group by label, name`, where.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (statistics.Point, error) {
		var p statistics.Point
		return p, row.Scan(&p.Label, &p.Name, &p.Plays, &p.DurationMs)
	})
}

// sizeOf is the video stream a play ended with, and the size of what the file
// holds or of what was delivered, which are the same unless transcoded.
const sizeOf = ` join lateral (select s.source, s.delivered from play_stream s
	where s.play_id = p.id and s.kind = 'video' order by s.segment desc limit 1) v on true`

// Sizes implements the statistics port.
func (h *History) Sizes(ctx context.Context, q history.Query, delivered bool) ([]statistics.Size, error) {
	side := func(name string) string {
		if !delivered {
			return `coalesce((v.source ->> '` + name + `')::int, 0)`
		}
		return `coalesce((v.delivered ->> '` + name + `')::int, (v.source ->> '` + name + `')::int, 0)`
	}
	where := filtered(q)
	rows, err := h.pool.Query(ctx, `select width, height, d, count(distinct g), coalesce(sum(ms), 0)::bigint
		from (select `+side("width")+` as width, `+side("height")+` as height, `+decisionOf+` as d, `+groupOf(q)+` as g,
				p.play_ms as ms`+playsFrom+sizeOf+where.clause()+`) x
		group by width, height, d`, where.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (statistics.Size, error) {
		var s statistics.Size
		return s, row.Scan(&s.Width, &s.Height, &s.Decision, &s.Plays, &s.DurationMs)
	})
}

// Streams implements the statistics port: it gives add each stream that ran
// between two times, in order of start. A play still going ends at now. The
// query must set no dates of its own.
func (h *History) Streams(
	ctx context.Context, q history.Query, from, until, now time.Time, add func(stats.Interval),
) error {
	where := filtered(q)
	where.add("p.started_at < ?", until)
	where.add("(p.stopped_at is null or p.stopped_at > ?)", from)
	rows, err := h.pool.Query(ctx, `select p.started_at, coalesce(p.stopped_at, `+where.arg(now)+`::timestamptz), `+
		decisionOf+playsFrom+where.clause()+` order by p.started_at, p.id`, where.args...)
	if err != nil {
		return err
	}
	var i stats.Interval
	_, err = pgx.ForEachRow(rows, []any{&i.Start, &i.End, &i.Class}, func() error {
		add(i)
		return nil
	})
	return err
}

// libraryAccess limits a library l to those the Jellyfin users linked to an
// account may open.
const libraryAccess = `exists (select 1 from account_jellyfin_user a join jellyfin_user u on u.id = a.user_id
	where a.account_id = ? and u.server_id = l.server_id and (u.all_libraries or exists (
		select 1 from jellyfin_user_library x where x.user_id = u.id and x.library_id = l.id)))`

// listed are the libraries a query may name.
func listed(q history.Query) *conditions {
	c := &conditions{}
	if q.Account != 0 {
		c.add(libraryAccess, q.Account)
	}
	if q.Server != 0 {
		c.add("l.server_id = ?", q.Server)
	}
	if q.Library != 0 {
		c.add("l.id = ?", q.Library)
	} else if !q.IncludeArchived {
		c.add("l.archived_at is null")
	}
	return c
}

// Shelves implements the statistics port.
func (h *History) Shelves(ctx context.Context, q history.Query) ([]statistics.Shelf, error) {
	where := listed(q)
	rows, err := h.pool.Query(ctx, `select l.id, l.server_id, l.name, coalesce(m.kind, ''), count(m.id)
		from library l left join media_item m on m.library_id = l.id and m.removed_at is null and m.superseded_by is null`+
		where.clause()+` group by l.id, m.kind order by lower(l.name), l.id, m.kind`, where.args...)
	if err != nil {
		return nil, err
	}
	var out []statistics.Shelf
	var shelf statistics.Shelf
	var kind string
	var count int
	_, err = pgx.ForEachRow(rows, []any{&shelf.ID, &shelf.Server, &shelf.Name, &kind, &count}, func() error {
		if len(out) == 0 || out[len(out)-1].ID != shelf.ID {
			out = append(out, statistics.Shelf{ID: shelf.ID, Server: shelf.Server, Name: shelf.Name, Counts: map[string]int{}})
		}
		if kind != "" {
			out[len(out)-1].Counts[kind] = count
		}
		return nil
	})
	return out, err
}

// RecentlyAdded implements the statistics port.
func (h *History) RecentlyAdded(
	ctx context.Context, q history.Query, kinds []string, limit int,
) ([]statistics.Added, error) {
	where := listed(q)
	where.add("m.removed_at is null and m.superseded_by is null and m.date_created is not null")
	where.add("m.kind = any(?)", kinds)
	rows, err := h.pool.Query(ctx, `select m.server_id, m.jellyfin_item_id, m.name, m.kind, l.name,
			coalesce(s.name, ''), m.date_created
		from media_item m join library l on l.id = m.library_id
		left join media_item s on s.server_id = m.server_id and s.jellyfin_item_id = m.series_item_id`+
		where.clause()+` order by m.date_created desc, m.id desc limit `+where.arg(limit), where.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (statistics.Added, error) {
		var a statistics.Added
		return a, row.Scan(&a.Server, &a.ItemID, &a.Name, &a.Kind, &a.Library, &a.Series, &a.At)
	})
}

// Preferences implements the statistics port.
func (h *History) Preferences(ctx context.Context, account int64) (statistics.Preferences, error) {
	var p statistics.Preferences
	err := h.pool.QueryRow(ctx, `select preferences from account where id = $1`, account).Scan(&p)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	return p, err
}

// Totals implements the statistics port: how much was played since each time;
// all of it since the zero time.
func (h *History) Totals(ctx context.Context, q history.Query, since []time.Time) ([]statistics.Totals, error) {
	where := filtered(q)
	rows, err := h.pool.Query(ctx, `select count(distinct x.g), coalesce(sum(x.ms), 0)::bigint
		from unnest(`+where.arg(since)+`::timestamptz[]) with ordinality as w(since, n)
		left join (select `+groupOf(q)+` as g, p.play_ms as ms, p.started_at`+playsFrom+where.clause()+`) x
			on x.started_at >= w.since
		group by w.n order by w.n`, where.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (statistics.Totals, error) {
		var t statistics.Totals
		return t, row.Scan(&t.Plays, &t.DurationMs)
	})
}
