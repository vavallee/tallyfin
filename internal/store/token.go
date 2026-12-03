package store

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vavallee/tallyfin/internal/auth"
)

var _ auth.TokenStore = (*Accounts)(nil)

const uniqueViolation = "23505"

// CreateToken implements auth.TokenStore. The share lock on the session makes
// a concurrent password reset wait, and so revoke this token too, or makes
// this wait, and so find the session revoked.
func (a *Accounts) CreateToken(ctx context.Context, t auth.NewToken) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		var account int64
		err := tx.QueryRow(ctx, `select account_id from session
			where token_hmac = $1 and key_id = $2 and revoked_at is null for share`, t.Session.MAC, t.Session.KeyID).Scan(&account)
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.ErrNoSession
		}
		if err != nil {
			return err
		}
		if err := roomForToken(ctx, tx, account); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `insert into api_token (public_id, secret_hmac, key_id, account_id, name, scopes, created_at, expires_at)
			values ($1, $2, $3, $4, $5, $6, $7, $8) returning id`,
			t.PublicID, t.Secret.MAC, t.Secret.KeyID, account, t.Name, t.Scopes, t.Created, t.Expires).Scan(&id)
	})
	var refused *pgconn.PgError
	if errors.As(err, &refused) && refused.Code == uniqueViolation && refused.ConstraintName == "api_token_live_name" {
		return 0, auth.ErrTokenNameTaken
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// roomForToken refuses an account that has auth.MaxTokens. The advisory lock,
// which only this takes, makes concurrent mints of an account count in turn.
func roomForToken(ctx context.Context, tx pgx.Tx, account int64) error {
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('api_token'), hashtext($1::bigint::text))`, account); err != nil {
		return err
	}
	var live int
	err := tx.QueryRow(ctx, `select count(*) from api_token where account_id = $1 and revoked_at is null`, account).Scan(&live)
	if err == nil && live >= auth.MaxTokens {
		err = auth.ErrTooManyTokens
	}
	return err
}

// Token implements auth.TokenStore.
func (a *Accounts) Token(ctx context.Context, publicID string) (auth.StoredToken, error) {
	var t auth.StoredToken
	err := a.pool.QueryRow(ctx, `select t.id, t.secret_hmac, t.key_id, t.scopes, t.expires_at, t.revoked_at is not null,
			a.id, a.role, a.is_owner, a.disabled
		from api_token t join account a on a.id = t.account_id where t.public_id = $1`, publicID).
		Scan(&t.ID, &t.Secret.MAC, &t.Secret.KeyID, &t.Scopes, &t.Expires, &t.Revoked,
			&t.Account.ID, &t.Account.Role, &t.Account.Owner, &t.Account.Disabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.StoredToken{}, auth.ErrNoToken
	}
	return t, err
}

// TouchToken implements auth.TokenStore. The row is locked while its previous
// address is read, so two uses at once report a change once.
func (a *Accounts) TouchToken(ctx context.Context, id int64, now time.Time, from netip.Addr, resolution time.Duration) (bool, error) {
	address := kept(from, a.discard)
	var changed bool
	err := a.pool.QueryRow(ctx, `update api_token t set last_used_at = $2, last_used_address = $3
		from (select id, last_used_address from api_token where id = $1 for update) old
		where t.id = old.id and (t.last_used_at is null or t.last_used_at <= $4)
		returning old.last_used_address is distinct from t.last_used_address`,
		id, now, address, now.Add(-resolution)).Scan(&changed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // recorded within the resolution
	}
	// A stored address going away is not a new one.
	return changed && !a.discard, err
}

// Tokens implements auth.TokenStore.
func (a *Accounts) Tokens(ctx context.Context, accountID int64) ([]auth.Token, error) {
	rows, err := a.pool.Query(ctx, `select id, public_id, name, scopes, created_at, expires_at, last_used_at, last_used_address
		from api_token where account_id = $1 and revoked_at is null order by id desc`, accountID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (auth.Token, error) {
		var t auth.Token
		var address *netip.Addr
		err := row.Scan(&t.ID, &t.PublicID, &t.Name, &t.Scopes, &t.Created, &t.Expires, &t.LastUsed, &address)
		if address != nil {
			t.LastUsedAddress = *address
		}
		return t, err
	})
}

// RevokeToken implements auth.TokenStore.
func (a *Accounts) RevokeToken(ctx context.Context, accountID, id int64, now time.Time) error {
	tag, err := a.pool.Exec(ctx, `update api_token set revoked_at = $3
		where id = $2 and account_id = $1 and revoked_at is null`, accountID, id, now)
	if err == nil && tag.RowsAffected() == 0 {
		err = auth.ErrNoToken
	}
	return err
}
