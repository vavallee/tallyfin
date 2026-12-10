package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

// History maintains the plays that have ended.
type History struct{ pool *pgxpool.Pool }

// NewHistory returns the store.
func NewHistory(pool *pgxpool.Pool) *History { return &History{pool} }

// keyOf is what a play has in common with those it may be grouped with.
const keyOf = `case when p.live_channel is null then p.jellyfin_item_id
	else p.live_channel || chr(31) || coalesce(p.live_program, '') end`

// groupedColumns are what play.Grouped is read from, with the play, its group
// and what it has in common with the plays it may be grouped with.
const groupedColumns = `p.id::text, coalesce(p.group_id::text, ''), p.watched, coalesce(p.start_position_ticks, 0),
	coalesce(p.final_position_ticks, 0), p.started_at, p.live_channel is not null, ` + keyOf

type groupedPlay struct {
	play.Grouped
	id, group, key string
}

func scanGrouped(row pgx.CollectableRow) (groupedPlay, error) {
	var p groupedPlay
	var start, final int64
	err := row.Scan(&p.id, &p.group, &p.Watched, &start, &final, &p.StartedAt, &p.Live, &p.key)
	p.Start, p.Final = time.Duration(start)*100, time.Duration(final)*100
	return p, err
}

// under is the group a play belongs to, given the last of its kind, if any.
func under(g play.Grouping, previous *groupedPlay, next groupedPlay) string {
	if previous != nil && g.Continues(previous.Grouped, next.Grouped) {
		return previous.group
	}
	return next.id
}

// group puts a play that has just closed into its group. One that does not
// count is in none.
func group(ctx context.Context, tx pgx.Tx, g play.Grouping, playID string) error {
	if _, err := tx.Exec(ctx, `update play set group_id = null where id = $1`, playID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `with this as (
			select p.*, `+keyOf+` as key from play p where p.id = $1 and p.counted
		)
		select `+groupedColumns+` from play p join this t on p.id = t.id
		union all
		(select `+groupedColumns+` from play p join this t
			on p.user_id = t.user_id and p.server_id = t.server_id and p.id <> t.id and p.started_at < t.started_at
		where p.counted and p.state = 'closed' and `+keyOf+` = t.key
		order by p.started_at desc limit 1)`, playID)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, scanGrouped)
	if err != nil || len(found) == 0 {
		return err
	}
	var previous *groupedPlay
	if len(found) > 1 {
		previous = &found[1]
		if previous.group == "" {
			previous.group = previous.id
		}
	}
	_, err = tx.Exec(ctx, `update play set group_id = $2 where id = $1`, playID, under(g, previous, found[0]))
	return err
}

// Regroup works out every group again with these settings, one user of a server
// at a time, and reports how many plays moved.
func (h *History) Regroup(ctx context.Context, g play.Grouping) (int, error) {
	rows, err := h.pool.Query(ctx, `select distinct server_id, user_id from play order by server_id, user_id`)
	if err != nil {
		return 0, err
	}
	type viewer struct{ server, user int64 }
	viewers, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (viewer, error) {
		var v viewer
		return v, row.Scan(&v.server, &v.user)
	})
	if err != nil {
		return 0, err
	}
	moved := 0
	for _, v := range viewers {
		err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
			n, err := regroup(ctx, tx, g, v.server, v.user)
			moved += n
			return err
		})
		if err != nil {
			return moved, err
		}
	}
	return moved, nil
}

func regroup(ctx context.Context, tx pgx.Tx, g play.Grouping, server, user int64) (int, error) {
	rows, err := tx.Query(ctx, `select `+groupedColumns+` from play p
		where p.server_id = $1 and p.user_id = $2 and p.counted and p.state = 'closed'
		order by p.started_at, p.id`, server, user)
	if err != nil {
		return 0, err
	}
	plays, err := pgx.CollectRows(rows, scanGrouped)
	if err != nil {
		return 0, err
	}
	last := map[string]*groupedPlay{}
	batch := &pgx.Batch{}
	for _, p := range plays {
		group := under(g, last[p.key], p)
		if group != p.group {
			batch.Queue(`update play set group_id = $2 where id = $1`, p.id, group)
		}
		p.group = group
		last[p.key] = &p
	}
	if batch.Len() == 0 {
		return 0, nil
	}
	return batch.Len(), tx.SendBatch(ctx, batch).Close()
}

// Delete removes plays that have ended, with their streams, changes,
// participants and stored documents, and reports how many there were. A play
// still going is left: its worker is writing it.
func (h *History) Delete(ctx context.Context, ids []string) (int, error) {
	gone, err := h.pool.Exec(ctx, `delete from play where id = any($1::uuid[]) and state = 'closed'`, ids)
	return int(gone.RowsAffected()), err
}
