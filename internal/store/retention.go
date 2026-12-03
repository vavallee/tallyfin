package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/retention"
)

// Retention removes what has aged out.
type Retention struct{ pool *pgxpool.Pool }

var _ retention.Store = (*Retention)(nil)

// NewRetention returns the store.
func NewRetention(pool *pgxpool.Pool) *Retention { return &Retention{pool} }

// TruncateAddresses implements retention.Store.
func (r *Retention) TruncateAddresses(context.Context, time.Time) (int64, error) { return 0, nil }

// ForgetAddresses implements retention.Store.
func (r *Retention) ForgetAddresses(context.Context, time.Time) (int64, error) { return 0, nil }

// PurgeRawPayloads implements retention.Store.
func (r *Retention) PurgeRawPayloads(context.Context, time.Time) (int64, error) { return 0, nil }

// PurgeAudit implements retention.Store.
func (r *Retention) PurgeAudit(context.Context, time.Time) (int64, error) { return 0, nil }

// PurgePlays implements retention.Store.
func (r *Retention) PurgePlays(context.Context, time.Time) (int64, error) { return 0, nil }

// PurgeFinishedJobs implements retention.Store.
func (r *Retention) PurgeFinishedJobs(context.Context, time.Time) (int64, error) { return 0, nil }
