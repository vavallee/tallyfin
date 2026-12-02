package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
)

var ErrOrphanCredential = errors.New("orphan")

type RekeyResult struct{ Total, Rewritten int }

func Rekey(context.Context, *pgxpool.Pool, *secretbox.Ring) (RekeyResult, error) {
	return RekeyResult{}, nil
}
