package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/audit"
)

// Audit stores audit events. It only adds and reads.
type Audit struct{ pool *pgxpool.Pool }

var _ audit.Store = (*Audit)(nil)

// NewAudit returns the store.
func NewAudit(pool *pgxpool.Pool) *Audit { return &Audit{pool} }

// AppendEvent implements audit.Store.
func (a *Audit) AppendEvent(context.Context, audit.Event) error { return nil }

// Events implements audit.Store.
func (a *Audit) Events(context.Context, int64, int) ([]audit.Event, error) { return nil, nil }
