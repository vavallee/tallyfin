package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// Accounts stores accounts, sessions and the setup token. It is the Store of
// auth.Service.
type Accounts struct {
	pool    *pgxpool.Pool
	discard bool // keep no client address
}

var _ auth.Store = (*Accounts)(nil)

// NewAccounts returns the store.
func NewAccounts(pool *pgxpool.Pool) *Accounts { return &Accounts{pool: pool} }

// WithoutAddresses makes the store keep no client address.
func (a *Accounts) WithoutAddresses() *Accounts { return &Accounts{pool: a.pool, discard: true} }

// kept is the address as stored: null when unknown or not to be kept.
func kept(address netip.Addr, discard bool) *netip.Addr {
	if discard || !address.IsValid() {
		return nil
	}
	return &address
}

const setupTokenKey = "setup_token"

type setupToken struct {
	KeyID string `json:"keyId"`
	MAC   []byte `json:"mac"`
}

// OwnerExists implements auth.Store.
func (a *Accounts) OwnerExists(ctx context.Context) (bool, error) {
	var exists bool
	err := a.pool.QueryRow(ctx, `select exists(select 1 from account where is_owner)`).Scan(&exists)
	return exists, err
}

// SetSetupToken implements auth.Store.
func (a *Accounts) SetSetupToken(ctx context.Context, token mac.Sum) error {
	value, err := json.Marshal(setupToken{token.KeyID, token.MAC})
	if err != nil {
		return err
	}
	_, err = a.pool.Exec(ctx, `insert into setting (key, value) values ($1, $2)
		on conflict (key) do update set value = excluded.value, updated_at = now()`, setupTokenKey, string(value))
	return err
}

// SetupToken implements auth.Store.
func (a *Accounts) SetupToken(ctx context.Context) (mac.Sum, error) {
	var value []byte
	err := a.pool.QueryRow(ctx, `select value from setting where key = $1`, setupTokenKey).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return mac.Sum{}, nil
	}
	if err != nil {
		return mac.Sum{}, err
	}
	var stored setupToken
	err = json.Unmarshal(value, &stored)
	return mac.Sum{KeyID: stored.KeyID, MAC: stored.MAC}, err
}

// CreateOwner implements auth.Store. The unique index on is_owner decides which
// of two concurrent callers wins; there is no check before the insert to race
// (B17).
func (a *Accounts) CreateOwner(ctx context.Context, username, passwordHash string) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `insert into account (role, is_owner, display_name) values ('admin', true, $1)
			on conflict (is_owner) where is_owner do nothing returning id`, username).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.ErrOwnerExists
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into identity (account_id, provider, subject, password_hash)
			values ($1, 'local', $2, $3)`, id, username, passwordHash); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `delete from setting where key = $1`, setupTokenKey)
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

const localAccount = `select a.id, a.role, a.is_owner, a.disabled, coalesce(i.password_hash, ''), i.password_version
	from account a join identity i on i.account_id = a.id and i.provider = 'local' `

func (a *Accounts) account(ctx context.Context, where string, value any) (auth.Account, error) {
	var found auth.Account
	err := a.pool.QueryRow(ctx, localAccount+where, value).
		Scan(&found.ID, &found.Role, &found.Owner, &found.Disabled, &found.PasswordHash, &found.PasswordVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.Account{}, auth.ErrNoAccount
	}
	return found, err
}

// LocalAccount implements auth.Store.
func (a *Accounts) LocalAccount(ctx context.Context, username string) (auth.Account, error) {
	return a.account(ctx, `where i.subject = $1`, username)
}

// AccountByID implements auth.Store.
func (a *Accounts) AccountByID(ctx context.Context, id int64) (auth.Account, error) {
	return a.account(ctx, `where a.id = $1`, id)
}

const revokeAccountSessions = `update session set revoked_at = now() where account_id = $1 and revoked_at is null`

// Rehash implements auth.Store.
func (a *Accounts) Rehash(ctx context.Context, accountID, version int64, passwordHash string) error {
	_, err := a.pool.Exec(ctx, `update identity set password_hash = $3
		where account_id = $1 and provider = 'local' and password_version = $2`, accountID, version, passwordHash)
	return err
}

// ChangePassword implements auth.Store.
func (a *Accounts) ChangePassword(ctx context.Context, change auth.PasswordChange) (auth.Changed, error) {
	var done auth.Changed
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `update identity set password_hash = $2, password_version = password_version + 1
			where account_id = $1 and provider = 'local' and ($3::bigint is null or password_version = $3)
			returning password_version`, change.AccountID, change.Hash, change.IfVersion).Scan(&done.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.ErrCredentials
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update account set disabled = disabled and not $2 where id = $1`,
			change.AccountID, change.Enable); err != nil {
			return err
		}
		// Sessions first: a token being minted holds a lock on its session, so
		// it is committed before this returns and the next statement sees it.
		tag, err := tx.Exec(ctx, revokeAccountSessions, change.AccountID)
		if err != nil {
			return err
		}
		done.Revoked = tag.RowsAffected()
		if !change.RevokeTokens {
			return nil
		}
		tag, err = tx.Exec(ctx, `update api_token set revoked_at = now() where account_id = $1 and revoked_at is null`,
			change.AccountID)
		done.Tokens = tag.RowsAffected()
		return err
	})
	return done, err
}

// SetRole changes an account's role and ends its sessions.
func (a *Accounts) SetRole(ctx context.Context, accountID int64, role authz.Role) error {
	return pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update account set role = $2 where id = $1`, accountID, role); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, revokeAccountSessions, accountID)
		return err
	})
}

// CreateSession implements auth.Store. The share lock on the identity row
// makes a concurrent password change wait for this insert, and so revoke it, or
// makes this insert wait for the change, and so find the version stale.
func (a *Accounts) CreateSession(ctx context.Context, s auth.NewSession) error {
	address := kept(s.Address, a.discard)
	return pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		if s.PasswordVersion != nil {
			var current int64
			err := tx.QueryRow(ctx, `select password_version from identity
				where account_id = $1 and provider = 'local' for share`, s.AccountID).Scan(&current)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && current != *s.PasswordVersion {
				return auth.ErrCredentials
			}
			if err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `insert into session (token_hmac, key_id, account_id, address, created_at, last_seen_at, expires_at)
			values ($1, $2, $3, $4, $5, $5, $6)`, s.Token.MAC, s.Token.KeyID, s.AccountID, address, s.Created, s.Expires)
		return err
	})
}

// Session implements auth.Store.
func (a *Accounts) Session(ctx context.Context, token mac.Sum) (auth.Session, error) {
	var s auth.Session
	err := a.pool.QueryRow(ctx, `select s.id, a.id, a.role, a.is_owner, a.disabled, s.last_seen_at, s.expires_at,
			s.revoked_at is not null
		from session s join account a on a.id = s.account_id where s.token_hmac = $1 and s.key_id = $2`,
		token.MAC, token.KeyID).
		Scan(&s.ID, &s.Account.ID, &s.Account.Role, &s.Account.Owner, &s.Account.Disabled, &s.LastSeen, &s.Expires, &s.Revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.Session{}, auth.ErrNoSession
	}
	return s, err
}

// TouchSession implements auth.Store.
func (a *Accounts) TouchSession(ctx context.Context, id int64, now time.Time, resolution time.Duration) error {
	_, err := a.pool.Exec(ctx, `update session set last_seen_at = $2 where id = $1 and last_seen_at <= $3`,
		id, now, now.Add(-resolution))
	return err
}

// RevokeSession implements auth.Store.
func (a *Accounts) RevokeSession(ctx context.Context, token mac.Sum, now time.Time) error {
	_, err := a.pool.Exec(ctx, `update session set revoked_at = $3
		where token_hmac = $1 and key_id = $2 and revoked_at is null`, token.MAC, token.KeyID, now)
	return err
}
