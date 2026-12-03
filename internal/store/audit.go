package store

import (
	"context"
	"net/netip"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/audit"
)

// Audit stores audit events. It only adds and reads.
type Audit struct {
	pool    *pgxpool.Pool
	discard bool // keep no client address
}

var _ audit.Store = (*Audit)(nil)

// NewAudit returns the store.
func NewAudit(pool *pgxpool.Pool) *Audit { return &Audit{pool: pool} }

// WithoutAddresses makes the store keep no client address.
func (a *Audit) WithoutAddresses() *Audit { return &Audit{pool: a.pool, discard: true} }

// AppendEvent implements audit.Store. Zero fields are stored as null.
func (a *Audit) AppendEvent(ctx context.Context, e audit.Event) error {
	address := kept(e.Address, a.discard)
	_, err := a.pool.Exec(ctx, `insert into audit_event
		(occurred_at, account_id, token_id, auth_method, address, action, target, outcome, request_id)
		values ($1, nullif($2::bigint, 0), nullif($3::bigint, 0), nullif($4, ''), $5, $6, nullif($7, ''), $8, nullif($9, ''))`,
		e.Occurred, e.AccountID, e.TokenID, e.Method, address, e.Action, e.Target, e.Outcome, e.RequestID)
	return err
}

// Events implements audit.Store.
func (a *Audit) Events(ctx context.Context, before int64, limit int) ([]audit.Event, error) {
	rows, err := a.pool.Query(ctx, `select id, occurred_at, coalesce(account_id, 0), coalesce(token_id, 0),
			coalesce(auth_method, ''), address, action, coalesce(target, ''), outcome, coalesce(request_id, '')
		from audit_event where $1::bigint = 0 or id < $1 order by id desc limit $2`, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (audit.Event, error) {
		var e audit.Event
		var address *netip.Addr
		err := row.Scan(&e.ID, &e.Occurred, &e.AccountID, &e.TokenID, &e.Method, &address,
			&e.Action, &e.Target, &e.Outcome, &e.RequestID)
		if address != nil {
			e.Address = *address
		}
		return e, err
	})
}
