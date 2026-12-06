package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/retention"
)

// Retention removes what has aged out.
type Retention struct{ pool *pgxpool.Pool }

var _ retention.Store = (*Retention)(nil)

// NewRetention returns the store.
func NewRetention(pool *pgxpool.Pool) *Retention { return &Retention{pool} }

// batch is how many rows one statement changes, so that a first run over a
// large table stays within the statement timeout.
const batch = 5000

// inBatches repeats a statement, whose last argument is its row limit, until it
// changes less than a full batch.
func inBatches(run func(limit int) (int64, error)) (int64, error) {
	var total int64
	for {
		n, err := run(batch)
		total += n
		if err != nil || n < batch {
			return total, err
		}
	}
}

// change runs each statement in batches with the given arguments.
func (r *Retention) change(ctx context.Context, statements []string, args ...any) (int64, error) {
	var total int64
	for _, statement := range statements {
		n, err := inBatches(func(limit int) (int64, error) {
			tag, err := r.pool.Exec(ctx, statement, append(slices.Clone(args), limit)...)
			return tag.RowsAffected(), err
		})
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// function calls one of the two functions through which the application may
// change old audit rows (migration 006).
func (r *Retention) function(ctx context.Context, call string, args ...any) (int64, error) {
	return inBatches(func(limit int) (int64, error) {
		var n int64
		err := r.pool.QueryRow(ctx, call, append(slices.Clone(args), limit)...).Scan(&n)
		return n, err
	})
}

// TruncateAddresses implements retention.Store.
func (r *Retention) TruncateAddresses(ctx context.Context, cutoff time.Time) (int64, error) {
	n, err := r.change(ctx, []string{
		`update session set address = host(network(set_masklen(address, case family(address) when 4 then 24 else 48 end)))::inet,
			address_truncated_at = now() where id in (select id from session
			where address is not null and address_truncated_at is null and created_at < $1 limit $2)`,
		`update play set remote_address = host(network(set_masklen(remote_address, case family(remote_address) when 4 then 24 else 48 end)))::inet,
			address_truncated_at = now() where id in (select id from play
			where remote_address is not null and address_truncated_at is null and started_at < $1 limit $2)`,
		// A raw payload keeps the address as Jellyfin sent it, so it goes with the
		// play's: the document is not parsed for a mask.
		`update raw_payload set document = document - 'RemoteEndPoint' where id in (select id from raw_payload
			where document ? 'RemoteEndPoint' and received_at < $1 limit $2)`,
		// No column marks a truncated token, so one already cut is passed over.
		`update api_token set last_used_address = host(network(set_masklen(last_used_address, case family(last_used_address) when 4 then 24 else 48 end)))::inet
			where id in (select id from api_token where last_used_at < $1 and last_used_address <>
				host(network(set_masklen(last_used_address, case family(last_used_address) when 4 then 24 else 48 end)))::inet limit $2)`,
	}, cutoff)
	if err != nil {
		return n, err
	}
	audited, err := r.function(ctx, `select audit_forget_addresses($1, true, $2)`, cutoff)
	return n + audited, err
}

// ForgetAddresses implements retention.Store.
func (r *Retention) ForgetAddresses(ctx context.Context, auditCutoff time.Time) (int64, error) {
	n, err := r.change(ctx, []string{
		`update session set address = null where id in (select id from session where address is not null limit $1)`,
		`update play set remote_address = null where id in (select id from play where remote_address is not null limit $1)`,
		`update raw_payload set document = document - 'RemoteEndPoint'
			where id in (select id from raw_payload where document ? 'RemoteEndPoint' limit $1)`,
		`update api_token set last_used_address = null
			where id in (select id from api_token where last_used_address is not null limit $1)`,
	})
	if err != nil {
		return n, err
	}
	audited, err := r.function(ctx, `select audit_forget_addresses($1, false, $2)`, auditCutoff)
	return n + audited, err
}

// PurgeRawPayloads implements retention.Store.
func (r *Retention) PurgeRawPayloads(ctx context.Context, cutoff time.Time) (int64, error) {
	return r.change(ctx, []string{
		`delete from raw_payload where id in (select id from raw_payload where received_at < $1 limit $2)`,
	}, cutoff)
}

// PurgeAudit implements retention.Store.
func (r *Retention) PurgeAudit(ctx context.Context, cutoff time.Time) (int64, error) {
	return r.function(ctx, `select audit_purge($1, $2)`, cutoff)
}

// PurgePlays implements retention.Store. What belongs to a play goes with it.
func (r *Retention) PurgePlays(ctx context.Context, cutoff time.Time) (int64, error) {
	return r.change(ctx, []string{`delete from play where id in (select id from play where started_at < $1 limit $2)`}, cutoff)
}

// PurgeFinishedJobs implements retention.Store.
func (r *Retention) PurgeFinishedJobs(ctx context.Context, cutoff time.Time) (int64, error) {
	return r.change(ctx, []string{`delete from job where id in
		(select id from job where status in ('done', 'failed', 'dead') and created_at < $1 limit $2)`}, cutoff)
}

// PurgeConnections implements retention.Store.
func (r *Retention) PurgeConnections(ctx context.Context, cutoff time.Time) (int64, error) {
	return r.change(ctx, []string{
		`delete from ingest_connection where id in (select id from ingest_connection where occurred_at < $1 limit $2)`,
	}, cutoff)
}
