package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/settings"
)

// Settings is settings.Store.
type Settings struct{ pool *pgxpool.Pool }

// NewSettings returns the settings store.
func NewSettings(pool *pgxpool.Pool) *Settings { return &Settings{pool: pool} }

// Values implements settings.Store.
func (s *Settings) Values(ctx context.Context) (map[string]json.RawMessage, error) { return nil, nil }

// Secrets implements settings.Store.
func (s *Settings) Secrets(ctx context.Context) (map[string]secretbox.Sealed, error) { return nil, nil }

// Apply implements settings.Store.
func (s *Settings) Apply(ctx context.Context, changes settings.Changes) error { return nil }
