package store

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/settings"
)

// Settings is settings.Store.
type Settings struct{ pool *pgxpool.Pool }

// NewSettings returns the settings store.
func NewSettings(pool *pgxpool.Pool) *Settings { return &Settings{pool: pool} }

// Values implements settings.Store.
func (s *Settings) Values(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.pool.Query(ctx, `select key, value from setting`)
	if err != nil {
		return nil, err
	}
	values := map[string]json.RawMessage{}
	var key string
	var value []byte
	_, err = pgx.ForEachRow(rows, []any{&key, &value}, func() error {
		values[key] = bytes.Clone(value)
		return nil
	})
	return values, err
}

// Secrets implements settings.Store.
func (s *Settings) Secrets(ctx context.Context) (map[string]secretbox.Sealed, error) {
	rows, err := s.pool.Query(ctx, `select key, key_id, ciphertext from setting_secret`)
	if err != nil {
		return nil, err
	}
	secrets := map[string]secretbox.Sealed{}
	var key string
	var sealed secretbox.Sealed
	_, err = pgx.ForEachRow(rows, []any{&key, &sealed.KeyID, &sealed.Ciphertext}, func() error {
		secrets[key] = secretbox.Sealed{KeyID: sealed.KeyID, Ciphertext: bytes.Clone(sealed.Ciphertext)}
		return nil
	})
	return secrets, err
}

// Apply implements settings.Store.
func (s *Settings) Apply(ctx context.Context, changes settings.Changes) error {
	batch := &pgx.Batch{}
	for key, value := range changes.Set {
		batch.Queue(`insert into setting (key, value) values ($1, $2)
			on conflict (key) do update set value = excluded.value, updated_at = now()`, key, string(value))
	}
	for key, sealed := range changes.SetSecrets {
		batch.Queue(`insert into setting_secret (key, key_id, ciphertext) values ($1, $2, $3)
			on conflict (key) do update set key_id = excluded.key_id, ciphertext = excluded.ciphertext, updated_at = now()`,
			key, sealed.KeyID, sealed.Ciphertext)
	}
	batch.Queue(`delete from setting where key = any($1)`, changes.Reset)
	batch.Queue(`delete from setting_secret where key = any($1)`, changes.RemoveSecrets)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return tx.SendBatch(ctx, batch).Close() })
}
