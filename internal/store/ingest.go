package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/ingest"
)

// Ingest keeps what the ingest workers produce.
type Ingest struct{ pool *pgxpool.Pool }

var _ ingest.Store = (*Ingest)(nil)

// NewIngest returns the store.
func NewIngest(pool *pgxpool.Pool) *Ingest { return &Ingest{pool} }

// Lease implements ingest.Store.
func (i *Ingest) Lease(context.Context, int64) (ingest.Lease, bool, error) {
	return nil, false, errors.New("not implemented")
}
