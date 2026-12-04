package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
)

// Upstreams stores upstreams, their credentials and their state. It is the
// Registry and States of outbound.Manager.
type Upstreams struct{ pool *pgxpool.Pool }

// NewUpstreams returns the store.
func NewUpstreams(pool *pgxpool.Pool) *Upstreams { return &Upstreams{pool} }

// Create adds an upstream and returns its id.
func (u *Upstreams) Create(ctx context.Context, kind string, base netpolicy.URL, address netpolicy.Policy, overrides []byte) (int64, error) {
	if overrides == nil {
		overrides = []byte("{}")
	}
	var id int64
	err := u.pool.QueryRow(ctx, `insert into upstream (kind, base_url, address_policy, policy)
		values ($1, $2, $3, $4) returning id`, kind, base.String(), address, string(overrides)).Scan(&id)
	return id, err
}

// SetURL changes where an upstream is.
func (u *Upstreams) SetURL(ctx context.Context, id int64, base netpolicy.URL) error {
	_, err := u.pool.Exec(ctx, `update upstream set base_url = $2, updated_at = now() where id = $1`, id, base.String())
	return err
}

// SetCredential stores or replaces an upstream's sealed secret.
func (u *Upstreams) SetCredential(ctx context.Context, id int64, kind, keyID string, ciphertext []byte) error {
	return pgx.BeginFunc(ctx, u.pool, func(tx pgx.Tx) error {
		var current *int64
		err := tx.QueryRow(ctx, `select credential_id from upstream where id = $1 for update`, id).Scan(&current)
		if err != nil {
			return err
		}
		if current != nil {
			_, err = tx.Exec(ctx, `update credential set type = $2, key_id = $3, ciphertext = $4, updated_at = now()
				where id = $1`, *current, kind, keyID, ciphertext)
			return err
		}
		_, err = tx.Exec(ctx, `with added as (
				insert into credential (type, key_id, ciphertext) values ($2, $3, $4) returning id)
			update upstream set credential_id = added.id from added where upstream.id = $1`,
			id, kind, keyID, ciphertext)
		return err
	})
}

// Delete removes an upstream, its state and its credential.
func (u *Upstreams) Delete(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, u.pool, func(tx pgx.Tx) error { return deleteUpstream(ctx, tx, id) })
}

func deleteUpstream(ctx context.Context, tx pgx.Tx, id int64) error {
	var credential *int64
	err := tx.QueryRow(ctx, `delete from upstream where id = $1 returning credential_id`, id).Scan(&credential)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || credential == nil {
		return err
	}
	_, err = tx.Exec(ctx, `delete from credential where id = $1`, *credential)
	return err
}

// Upstream implements outbound.Registry.
func (u *Upstreams) Upstream(ctx context.Context, id int64) (upstream.Record, error) {
	r := upstream.Record{ID: id}
	err := u.pool.QueryRow(ctx, `select u.kind, u.base_url, u.address_policy, u.policy,
			coalesce(c.type, ''), coalesce(c.key_id, ''), c.ciphertext
		from upstream u left join credential c on c.id = u.credential_id where u.id = $1`, id).
		Scan(&r.Kind, &r.BaseURL, &r.AddressPolicy, &r.Overrides, &r.CredentialType, &r.KeyID, &r.Ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return upstream.Record{}, upstream.ErrNoUpstream
	}
	return r, err
}

type quota struct {
	Day  string `json:"day"`
	Used int    `json:"used"`
}

// LoadState implements outbound.States. An upstream never saved has the zero
// state.
func (u *Upstreams) LoadState(ctx context.Context, id int64) (upstream.State, error) {
	var (
		s                      upstream.State
		success, failure, hold *time.Time
		outcome, cause         *string
		breaker, quotaJSON     []byte
	)
	err := u.pool.QueryRow(ctx, `select outcome, last_success_at, last_failure_at, hold_until, hold_cause,
			breaker, quota, credential_mac
		from upstream_state where upstream_id = $1`, id).
		Scan(&outcome, &success, &failure, &hold, &cause, &breaker, &quotaJSON, &s.CredentialMAC)
	if errors.Is(err, pgx.ErrNoRows) {
		return upstream.State{}, nil
	}
	if err != nil {
		return upstream.State{}, err
	}
	var used quota
	if err := errors.Join(json.Unmarshal(breaker, &s.Breaker), json.Unmarshal(quotaJSON, &used)); err != nil {
		return upstream.State{}, err
	}
	s.QuotaDay, s.QuotaUsed = used.Day, used.Used
	s.LastSuccess, s.LastFailure, s.HoldUntil = utc(success), utc(failure), utc(hold)
	s.Outcome, s.HoldCause = outcomeOf(outcome), outcomeOf(cause)
	return s, nil
}

// SaveState implements outbound.States. It writes only upstream_state, never
// the row the administrator edits (B29).
func (u *Upstreams) SaveState(ctx context.Context, id int64, s upstream.State) error {
	breaker, err := json.Marshal(s.Breaker)
	if err != nil {
		return err
	}
	used, err := json.Marshal(quota{s.QuotaDay, s.QuotaUsed})
	if err != nil {
		return err
	}
	_, err = u.pool.Exec(ctx, `insert into upstream_state (upstream_id, outcome, last_success_at,
			last_failure_at, hold_until, hold_cause, breaker, quota, credential_mac, updated_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
		on conflict (upstream_id) do update set outcome = excluded.outcome,
			last_success_at = excluded.last_success_at, last_failure_at = excluded.last_failure_at,
			hold_until = excluded.hold_until, hold_cause = excluded.hold_cause, breaker = excluded.breaker,
			quota = excluded.quota, credential_mac = excluded.credential_mac, updated_at = now()`,
		id, nullable(string(s.Outcome)), nullableTime(s.LastSuccess), nullableTime(s.LastFailure),
		nullableTime(s.HoldUntil), nullable(string(s.HoldCause)), string(breaker), string(used), s.CredentialMAC)
	return err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullableTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func utc(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

func outcomeOf(s *string) upstream.Outcome {
	if s == nil {
		return ""
	}
	return upstream.Outcome(*s)
}
