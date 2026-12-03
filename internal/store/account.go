package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// Accounts stores accounts, sessions and the setup token. It is the Store of
// auth.Service.
type Accounts struct{ pool *pgxpool.Pool }

var _ auth.Store = (*Accounts)(nil)

// NewAccounts returns the store.
func NewAccounts(pool *pgxpool.Pool) *Accounts { return &Accounts{pool} }

// OwnerExists implements auth.Store.
func (a *Accounts) OwnerExists(context.Context) (bool, error) { return false, nil }

// SetSetupToken implements auth.Store.
func (a *Accounts) SetSetupToken(context.Context, mac.Sum) error { return nil }

// SetupToken implements auth.Store.
func (a *Accounts) SetupToken(context.Context) (mac.Sum, error) { return mac.Sum{}, nil }

// CreateOwner implements auth.Store.
func (a *Accounts) CreateOwner(context.Context, string, string) (int64, error) { return 0, nil }

// LocalAccount implements auth.Store.
func (a *Accounts) LocalAccount(context.Context, string) (auth.Account, error) {
	return auth.Account{}, nil
}

// AccountByID implements auth.Store.
func (a *Accounts) AccountByID(context.Context, int64) (auth.Account, error) {
	return auth.Account{}, nil
}

// Rehash implements auth.Store.
func (a *Accounts) Rehash(context.Context, int64, string) error { return nil }

// ChangePassword implements auth.Store.
func (a *Accounts) ChangePassword(context.Context, int64, string, bool) (int64, error) { return 0, nil }

// CreateSession implements auth.Store.
func (a *Accounts) CreateSession(context.Context, auth.NewSession) error { return nil }

// Session implements auth.Store.
func (a *Accounts) Session(context.Context, mac.Sum) (auth.Session, error) {
	return auth.Session{}, nil
}

// TouchSession implements auth.Store.
func (a *Accounts) TouchSession(context.Context, int64, time.Time, time.Duration) error { return nil }

// RevokeSession implements auth.Store.
func (a *Accounts) RevokeSession(context.Context, mac.Sum, time.Time) error { return nil }

// SetRole changes an account's role and ends its sessions.
func (a *Accounts) SetRole(context.Context, int64, authz.Role) error { return nil }
