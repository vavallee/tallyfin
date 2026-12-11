package store

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/vavallee/tallyfin/internal/history"
)

// decisionOf is how a play was streamed: the most that was done to any of its
// streams, or what the client said at first when no stream says.
const decisionOf = `coalesce(
	(select case when bool_or(s.decision in ('transcode', 'burn_in')) then 'transcode'
			when bool_or(s.decision = 'copy') then 'copy' else 'direct_play' end
		from play_stream s where s.play_id = p.id and s.decision is not null having count(*) > 0),
	case p.initial_play_method when 'Transcode' then 'transcode' when 'DirectStream' then 'copy' else 'direct_play' end)`

const playsFrom = ` from play p
	join jellyfin_user u on u.id = p.user_id
	left join media_item m on m.id = p.media_item_id
	left join library l on l.id = m.library_id`

// sortColumns are the SQL of each column rows can be ordered by.
var sortColumns = map[history.Sort]string{
	history.ByDate: "p.started_at", history.ByStarted: "g.started_at", history.ByStopped: "g.stopped_at",
	history.ByDuration: "g.play_ms", history.ByPaused: "g.paused_ms",
	history.ByUser:    "lower(coalesce(u.friendly_name, u.name))",
	history.ByAddress: "p.remote_address", history.ByPlatform: "lower(p.device_type)",
	history.ByProduct: "lower(p.client)", history.ByPlayer: "lower(p.device_name)", history.ByTitle: "lower(p.title)",
}

// conditions builds a where clause. Its text is only ever this file's; what a
// caller gave goes in the arguments.
type conditions struct {
	where []string
	args  []any
}

// add takes a condition with a ? for each argument.
func (c *conditions) add(condition string, args ...any) {
	for _, arg := range args {
		c.args = append(c.args, arg)
		condition = strings.Replace(condition, "?", "$"+strconv.Itoa(len(c.args)), 1)
	}
	c.where = append(c.where, condition)
}

func (c *conditions) clause() string {
	if len(c.where) == 0 {
		return ""
	}
	return " where " + strings.Join(c.where, " and ")
}

// visible are the conditions every listing has: whose the plays may be, and
// which kinds of play it lists.
func visible(q history.Query) *conditions {
	c := &conditions{}
	if q.Account != 0 {
		c.add(`p.user_id in (select user_id from account_jellyfin_user where account_id = ?)`, q.Account)
	}
	// A play still going has not been judged yet.
	switch q.Counted {
	case history.CountedOnly:
		c.add(`(p.counted or p.state = 'open')`)
	case history.UncountedOnly:
		c.add(`not p.counted and p.state = 'closed'`)
	}
	if !q.IncludeActivity {
		c.add(`p.state = 'closed'`)
	}
	return c
}

// filtered adds what the query selects.
func filtered(q history.Query) *conditions {
	c := visible(q)
	for _, f := range []struct {
		set       bool
		condition string
		value     any
	}{
		{q.Server != 0, `p.server_id = ?`, q.Server},
		{q.UserID != 0, `p.user_id = ?`, q.UserID},
		{q.User != "", `u.name = ?`, q.User},
		{q.Library != 0, `m.library_id = ?`, q.Library},
		{q.Item != "", `p.jellyfin_item_id = ?`, q.Item},
		{q.Parent != "", `? in (m.season_item_id, m.album_item_id)`, q.Parent},
		{q.Grandparent != "", `? in (m.series_item_id, m.artist_item_id)`, q.Grandparent},
		{
			q.Within != "",
			`? in (p.jellyfin_item_id, m.series_item_id, m.season_item_id, m.album_item_id, m.artist_item_id)`, q.Within,
		},
		{!q.From.IsZero(), `p.started_at >= ?`, q.From},
		{!q.Until.IsZero(), `p.started_at < ?`, q.Until},
		{len(q.Classes) > 0, `p.class = any(?)`, q.Classes},
		{q.Decision != "", decisionOf + ` = ?`, q.Decision},
		{q.GroupID != "", `p.group_id = ?`, q.GroupID},
		{len(q.IDs) > 0, `p.id = any(?::uuid[])`, q.IDs},
	} {
		if f.set {
			c.add(f.condition, f.value)
		}
	}
	if q.Provider != "" {
		c.add(`m.provider_ids ->> ?::text = ?`, q.Provider, q.ProviderID)
	}
	if q.Search != "" {
		search(c, q)
	}
	// A user or library asked for by name is shown even when archived.
	if !q.IncludeArchived && q.UserID == 0 && q.User == "" {
		c.add(`u.archived_at is null`)
	}
	if !q.IncludeArchived && q.Library == 0 {
		c.add(`l.archived_at is null`)
	}
	return c
}

var likeLiteral = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func search(c *conditions, q history.Query) {
	columns := []string{"p.title", "u.name", "u.friendly_name", "p.client", "p.device_name",
		"p.title_snapshot ->> 'seriesName'", "p.title_snapshot ->> 'album'", "p.title_snapshot ->> 'albumArtist'", "p.live_channel"}
	if q.SearchAddresses {
		columns = append(columns, "host(p.remote_address)")
	}
	pattern := "%" + likeLiteral.Replace(q.Search) + "%"
	matching := make([]string, len(columns))
	args := make([]any, len(columns))
	for i, column := range columns {
		matching[i], args[i] = column+" ilike ?", pattern
	}
	c.add("("+strings.Join(matching, " or ")+")", args...)
}

// grouped is the plays a clause selects, as rows: one for each group, or one
// for each play.
func grouped(q history.Query, where *conditions) string {
	key := "p.id"
	if q.Grouping {
		key = "coalesce(p.group_id, p.id)"
	}
	return `with g as (
		select min(p.started_at) as started_at,
			case when bool_or(p.state = 'open') then null else max(p.stopped_at) end as stopped_at,
			sum(p.play_ms)::bigint as play_ms, sum(p.paused_ms)::bigint as paused_ms,
			sum(p.unobserved_ms)::bigint as unobserved_ms, max(p.percent) as percent, bool_or(p.watched) as watched,
			array_agg(p.id::text order by p.started_at, p.id) as ids,
			(array_agg(p.id order by p.started_at desc, p.id desc))[1] as latest
		` + playsFrom + where.clause() + `
		group by ` + key + `) `
}

// Plays implements the history port.
func (h *History) Plays(ctx context.Context, q history.Query) (history.Page, error) {
	var page history.Page
	totals := func(where *conditions, count *int, duration *int64) error {
		return h.pool.QueryRow(ctx, grouped(q, where)+`select count(*), coalesce(sum(g.play_ms), 0)::bigint from g`,
			where.args...).Scan(count, duration)
	}
	where := filtered(q)
	if err := totals(visible(q), &page.Total, &page.DurationMs); err != nil {
		return page, err
	}
	if err := totals(where, &page.Filtered, &page.FilteredDuration); err != nil {
		return page, err
	}
	var err error
	page.Rows, err = h.rows(ctx, q, where)
	return page, err
}

func (h *History) rows(ctx context.Context, q history.Query, where *conditions) ([]history.Row, error) {
	column, known := sortColumns[q.Sort]
	if !known {
		return nil, fmt.Errorf("%q is not a column to sort by", q.Sort)
	}
	direction := " asc"
	if q.Descending {
		direction = " desc"
	}
	args := append(where.args, q.Limit, q.Offset)
	rows, err := h.pool.Query(ctx, grouped(q, where)+`
		select p.id::text, coalesce(p.group_id::text, ''), g.ids, p.server_id, p.user_id, coalesce(m.library_id, 0),
			u.name, coalesce(u.friendly_name, ''), u.archived_at is not null, p.jellyfin_item_id, p.title,
			p.title_snapshot, coalesce(p.class, ''), coalesce(p.client, ''), coalesce(p.client_version, ''),
			coalesce(p.device_name, ''), coalesce(p.device_type, ''), coalesce(host(p.remote_address), ''),
			coalesce(p.network_class, ''), g.started_at, g.stopped_at, g.play_ms, g.paused_ms, g.unobserved_ms,
			g.percent::float8, g.watched, p.counted, p.state = 'open', `+decisionOf+`,
			coalesce(p.live_channel, ''), coalesce(p.live_program, ''), coalesce(p.media_source_id, ''),
			coalesce(p.end_reason, ''), p.pause_count, p.start_position_ticks, p.final_position_ticks, p.runtime_ticks
		from g join play p on p.id = g.latest
			join jellyfin_user u on u.id = p.user_id
			left join media_item m on m.id = p.media_item_id
		order by `+column+direction+` nulls last, p.id`+direction+`
		limit $`+strconv.Itoa(len(args)-1)+` offset $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (history.Row, error) {
		var r history.Row
		err := row.Scan(&r.ID, &r.GroupID, &r.PlayIDs, &r.Server, &r.UserID, &r.Library,
			&r.User, &r.FriendlyName, &r.UserArchived, &r.ItemID, &r.Title,
			&r.Snapshot, &r.Class, &r.Client, &r.ClientVersion,
			&r.DeviceName, &r.DeviceType, &r.Address,
			&r.Network, &r.StartedAt, &r.StoppedAt, &r.PlayMs, &r.PausedMs, &r.UnobservedMs,
			&r.Percent, &r.Watched, &r.Counted, &r.Open, &r.Decision,
			&r.LiveChannel, &r.LiveProgram, &r.MediaSourceID,
			&r.EndReason, &r.PauseCount, &r.StartTicks, &r.FinalTicks, &r.RunTicks)
		return r, err
	})
}

// Play implements the history port: one play by itself, of any kind, among
// those of the account when one is given.
func (h *History) Play(ctx context.Context, account int64, id string) (history.Detail, error) {
	var detail history.Detail
	q := history.Query{
		Account: account, IDs: []string{id}, Counted: history.CountedAll, IncludeActivity: true, IncludeArchived: true,
		Sort: history.ByDate, Limit: 1,
	}
	found, err := h.rows(ctx, q, filtered(q))
	if err != nil {
		return detail, err
	}
	if len(found) == 0 {
		return detail, history.ErrNotFound
	}
	detail.Row = found[0]
	if detail.Streams, err = h.streams(ctx, id); err != nil {
		return detail, err
	}
	if detail.Changes, err = h.changes(ctx, id); err != nil {
		return detail, err
	}
	rows, err := h.pool.Query(ctx, `select coalesce(u.friendly_name, u.name) from play_participant pp
		join jellyfin_user u on u.id = pp.user_id where pp.play_id = $1 order by 1`, id)
	if err != nil {
		return detail, err
	}
	detail.Participants, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return detail, err
}

func (h *History) streams(ctx context.Context, id string) ([]history.Stream, error) {
	rows, err := h.pool.Query(ctx, `select kind, segment, valid_from, valid_to, source, delivered, coalesce(decision, ''),
			transcode_reasons, coalesce(hardware, '')
		from play_stream where play_id = $1 order by segment, kind desc`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (history.Stream, error) {
		var s history.Stream
		return s, row.Scan(&s.Kind, &s.Segment, &s.From, &s.To, &s.Source, &s.Delivered, &s.Decision,
			&s.TranscodeReasons, &s.Hardware)
	})
}

func (h *History) changes(ctx context.Context, id string) ([]history.Change, error) {
	rows, err := h.pool.Query(ctx, `select changed_at, position_ticks, changes, cause
		from stream_change where play_id = $1 order by changed_at, id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (history.Change, error) {
		var c history.Change
		return c, row.Scan(&c.At, &c.PositionTicks, &c.Changes, &c.Cause)
	})
}
