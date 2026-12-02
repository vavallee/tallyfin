package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
)

type Upstreams struct{}

func NewUpstreams(*pgxpool.Pool) *Upstreams { return &Upstreams{} }

func (*Upstreams) Create(context.Context, string, netpolicy.URL, netpolicy.Policy, []byte) (int64, error) {
	return 0, nil
}
func (*Upstreams) SetURL(context.Context, int64, netpolicy.URL) error { return nil }
func (*Upstreams) SetCredential(context.Context, int64, string, string, []byte) error {
	return nil
}
func (*Upstreams) Upstream(context.Context, int64) (upstream.Record, error) {
	return upstream.Record{}, nil
}
func (*Upstreams) LoadState(context.Context, int64) (upstream.State, error) {
	return upstream.State{}, nil
}
func (*Upstreams) SaveState(context.Context, int64, upstream.State) error { return nil }
