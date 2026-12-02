package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
)

// ErrOrphanCredential means a stored secret has no upstream, so what it is
// bound to is unknown.
var ErrOrphanCredential = errors.New("credential belongs to no upstream")

// RekeyResult counts what Rekey did.
type RekeyResult struct{ Total, Rewritten int }

type storedCredential struct {
	ID         int64
	Type       string
	KeyID      string
	Ciphertext []byte
	UpstreamID *int64
}

// Rekey re-encrypts every stored secret under the ring's active key, in one
// transaction: either all of them move or none does. Every secret is opened,
// including those already under the active key, so success means the whole
// table is readable.
func Rekey(ctx context.Context, pool *pgxpool.Pool, ring *secretbox.Ring) (RekeyResult, error) {
	var result RekeyResult
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		credentials, err := lockCredentials(ctx, tx)
		if err != nil {
			return err
		}
		result.Total = len(credentials)
		for _, credential := range credentials {
			rewritten, err := rekeyOne(ctx, tx, ring, credential)
			if err != nil {
				return fmt.Errorf("credential %d: %w", credential.ID, err)
			}
			if rewritten {
				result.Rewritten++
			}
		}
		return nil
	})
	if err != nil {
		return RekeyResult{}, err
	}
	return result, nil
}

// lockCredentials reads every secret and keeps others from writing until the
// transaction ends.
func lockCredentials(ctx context.Context, tx pgx.Tx) ([]storedCredential, error) {
	if _, err := tx.Exec(ctx, `lock table credential in share row exclusive mode`); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `select c.id, c.type, c.key_id, c.ciphertext, u.id
		from credential c left join upstream u on u.credential_id = c.id order by c.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[storedCredential])
}

func rekeyOne(ctx context.Context, tx pgx.Tx, ring *secretbox.Ring, c storedCredential) (bool, error) {
	if c.UpstreamID == nil {
		return false, ErrOrphanCredential
	}
	binding := secretbox.Binding{Type: c.Type, OwnerID: *c.UpstreamID}
	plaintext, err := ring.Open(secretbox.Sealed{KeyID: c.KeyID, Ciphertext: c.Ciphertext}, binding)
	if err != nil || c.KeyID == ring.ActiveID() {
		return false, err
	}
	sealed, err := ring.Seal(plaintext, binding)
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `update credential set key_id = $2, ciphertext = $3, updated_at = now() where id = $1`,
		c.ID, sealed.KeyID, sealed.Ciphertext)
	return true, err
}
