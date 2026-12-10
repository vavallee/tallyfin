package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
)

// Ingest keeps what the ingest workers produce.
type Ingest struct{ pool *pgxpool.Pool }

var _ ingest.Store = (*Ingest)(nil)

// NewIngest returns the store.
func NewIngest(pool *pgxpool.Pool) *Ingest { return &Ingest{pool} }

// leaseName is the application name of the connections that hold leases.
const leaseName = "tallyfin-ingest"

// lease is the advisory lock of one server, held by the session of its own
// connection, which also makes every write. When the connection ends the lock
// is gone and so is the ability to write, so a process that lost the lock
// cannot write beside the one that took it.
type lease struct {
	conn   *pgx.Conn
	server int64
}

// Lease implements ingest.Store. The lock is keyed by the schema too, so that
// databases sharing a server (the tests) do not meet.
func (i *Ingest) Lease(ctx context.Context, serverID int64) (ingest.Lease, bool, error) {
	cfg := i.pool.Config().ConnConfig.Copy()
	cfg.RuntimeParams = maps.Clone(cfg.RuntimeParams)
	cfg.RuntimeParams["application_name"] = leaseName
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, false, err
	}
	var held bool
	err = conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtext(current_schema() || '.ingest'), $1::int)`,
		serverID%(1<<31-1)).Scan(&held)
	if err != nil || !held {
		return nil, false, errors.Join(err, closeQuietly(conn))
	}
	return &lease{conn, serverID}, true, nil
}

func closeQuietly(conn *pgx.Conn) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return conn.Close(ctx)
}

// Release implements ingest.Lease.
func (l *lease) Release() { _ = closeQuietly(l.conn) }

// Load implements ingest.Lease.
func (l *lease) Load(ctx context.Context) (ingest.Saved, error) {
	var body []byte
	err := l.conn.QueryRow(ctx, `select state from ingest_state where server_id = $1`, l.server).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return ingest.Saved{}, nil
	}
	if err != nil {
		return ingest.Saved{}, err
	}
	var saved ingest.Saved
	return saved, json.Unmarshal(body, &saved)
}

// Connected implements ingest.Lease.
func (l *lease) Connected(ctx context.Context, change ingest.Change) error {
	_, err := l.conn.Exec(ctx, `insert into ingest_connection (server_id, occurred_at, status, outcome)
		values ($1, $2, $3, nullif($4, ''))`, l.server, change.At, string(change.Status), change.Outcome)
	return err
}

// Save implements ingest.Lease.
func (l *lease) Save(ctx context.Context, batch ingest.Batch) error {
	state, err := json.Marshal(batch.Saved)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, l.conn, func(tx pgx.Tx) error {
		w := &writer{ctx: ctx, tx: tx, server: l.server, batch: batch, users: map[string]int64{}}
		for _, e := range batch.Events {
			if err := w.event(e); err != nil {
				return err
			}
		}
		for _, p := range batch.Saved.State.Open {
			if err := w.update(p); err != nil {
				return err
			}
		}
		if err := w.payloads(); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into ingest_state (server_id, state, updated_at) values ($1, $2, now())
			on conflict (server_id) do update set state = excluded.state, updated_at = excluded.updated_at`,
			l.server, string(state))
		return err
	})
}

// writer is one Save.
type writer struct {
	ctx    context.Context
	tx     pgx.Tx
	server int64
	batch  ingest.Batch
	users  map[string]int64 // Jellyfin user id to row, as far as this save knows
}

func (w *writer) event(e play.Event) error {
	switch e.Kind {
	case play.Opened:
		return w.open(e.Play)
	case play.Restreamed:
		return w.restream(e)
	case play.Closed:
		return w.close(e.Play)
	case play.Rejoined, play.Reached:
		return nil // the play is written with the open ones
	}
	return nil
}

// user is the row of a Jellyfin user, made if the directory has not met them.
func (w *writer) user(id string) (int64, error) {
	if row, ok := w.users[id]; ok {
		return row, nil
	}
	name := w.batch.UserNames[id]
	if name == "" {
		name = id
	}
	var row int64
	err := w.tx.QueryRow(w.ctx, `insert into jellyfin_user (server_id, jellyfin_user_id, name) values ($1, $2, $3)
		on conflict (server_id, jellyfin_user_id) do update set name = jellyfin_user.name returning id`,
		w.server, id, name).Scan(&row)
	w.users[id] = row
	return row, err
}

func ticks(d time.Duration) int64 { return d.Nanoseconds() / 100 }

func (w *writer) open(p play.Instance) error {
	user, err := w.user(p.UserID)
	if err != nil {
		return err
	}
	d := w.batch.Descriptions[p.ID]
	snapshot, err := json.Marshal(d.Snapshot)
	if err != nil {
		return err
	}
	_, err = w.tx.Exec(w.ctx, `insert into play (id, server_id, user_id, jellyfin_session_id, media_item_id, jellyfin_item_id,
			title, title_snapshot, media_source_id, class, client, client_version, device_name, device_id, device_type,
			started_at, last_observed_at, start_position_ticks, is_initial, initial_play_method, source)
		values ($1, $2, $3, $4, (select id from media_item where server_id = $2 and jellyfin_item_id = $5), $5,
			$6, $7, nullif($8, ''), nullif($9, ''), nullif($10, ''), nullif($11, ''), nullif($12, ''), nullif($13, ''),
			nullif($14, ''), $15, $15, $16, $17, nullif($18, ''), 'live')`,
		p.ID, w.server, user, p.SessionID, p.ItemID, d.Title, string(snapshot), p.Segment.MediaSourceID, string(p.Class),
		d.Client, d.ClientVersion, d.DeviceName, p.DeviceID, d.DeviceType, p.StartedAt, ticks(p.StartPosition), p.Initial,
		p.InitialPlayMethod)
	if err != nil {
		return err
	}
	return w.segment(p.ID, p.Segment)
}

// update writes what changes while a play goes on, and when it ends. The
// address of a play already cut is not written over.
func (w *writer) update(p play.Instance) error {
	rule, err := json.Marshal(p.Rule)
	if err != nil {
		return err
	}
	var live, program string
	if p.Live != nil {
		live = p.Live.Channel
		if p.Live.Program != nil {
			program = p.Live.Program.Title
		}
	}
	state := "open"
	if !p.StoppedAt.IsZero() {
		state = "closed"
	}
	_, err = w.tx.Exec(w.ctx, `update play set
			jellyfin_session_id = $2, media_source_id = nullif($3, ''),
			remote_address = case when address_truncated_at is null then nullif($4, '')::inet else remote_address end,
			network_class = nullif($5, ''), last_observed_at = $6, last_checkin_at = nullif($7, '0001-01-01'::timestamptz),
			play_ms = $8, paused_ms = $9, unobserved_ms = $10, pause_count = $11,
			final_position_ticks = $12, max_position_ticks = greatest(coalesce(max_position_ticks, 0), $12),
			runtime_ticks = $13, watched = $14, percent = $15, watched_rule = $16, state = $17,
			stopped_at = nullif($18, '0001-01-01'::timestamptz), end_reason = nullif($19, ''), counted = $20,
			is_initial = $21, live_channel = nullif($22, ''), live_program = nullif($23, '')
		where id = $1`,
		p.ID, p.SessionID, p.Segment.MediaSourceID, p.RemoteAddress, string(p.Network), p.CreditedTo, p.CheckInAt,
		p.PlayedFor.Milliseconds(), p.PausedFor.Milliseconds(), p.UnobservedFor.Milliseconds(), p.PauseCount,
		ticks(p.Position), ticks(p.Runtime), p.Watched, p.Percent, string(rule), state, p.StoppedAt, string(p.EndReason),
		p.Counted, p.Initial, live, program)
	if err != nil {
		return err
	}
	return w.participants(p)
}

func (w *writer) participants(p play.Instance) error {
	for _, id := range p.Participants {
		user, err := w.user(id)
		if err != nil {
			return err
		}
		if _, err := w.tx.Exec(w.ctx, `insert into play_participant (play_id, user_id)
			select id, $2 from play where id = $1 on conflict do nothing`, p.ID, user); err != nil {
			return err
		}
	}
	return nil
}

// close ends the play and cuts its segments to the time it ended: a play that
// stopped at its last check-in is stored as ending then.
func (w *writer) close(p play.Instance) error {
	if err := w.update(p); err != nil {
		return err
	}
	_, err := w.tx.Exec(w.ctx, `update play_stream set valid_from = least(valid_from, $2),
		valid_to = least(valid_to, $2) where play_id = $1`, p.ID, p.StoppedAt)
	if err != nil {
		return err
	}
	return group(w.ctx, w.tx, w.batch.Grouping, p.ID)
}

type field struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

func (w *writer) restream(e play.Event) error {
	c := e.Change
	if _, err := w.tx.Exec(w.ctx, `update play_stream set valid_to = least(valid_to, $3)
		where play_id = $1 and segment = $2`, e.Play.ID, c.Previous.Ordinal, c.At); err != nil {
		return err
	}
	fields := make([]field, len(c.Fields))
	for i, f := range c.Fields {
		fields[i] = field{f.Field, f.Before, f.After}
	}
	changes, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if _, err := w.tx.Exec(w.ctx, `insert into stream_change (play_id, changed_at, position_ticks, changes, cause)
		select id, $2, $3, $4, $5 from play where id = $1`, e.Play.ID, c.At, ticks(c.Position), string(changes), string(c.Cause)); err != nil {
		return err
	}
	return w.segment(e.Play.ID, e.Play.Segment)
}

// payloads stores each document once, however often it is seen.
func (w *writer) payloads() error {
	for _, p := range w.batch.Payloads {
		hash := sha256.Sum256(p.Body)
		_, err := w.tx.Exec(w.ctx, `insert into raw_payload (server_id, received_at, source, message_type, session_id,
				play_id, document, payload_hash)
			select $1, $2, $3, 'Sessions', $4, $5, $6, $7 where exists (select 1 from play where id = $5)
			on conflict (server_id, payload_hash) do nothing`,
			w.server, p.Received, p.Source, p.SessionID, p.PlayID, string(p.Body), hash[:])
		if err != nil {
			return err
		}
	}
	return nil
}
