package store

import (
	"context"
	"net/netip"
	"time"

	"github.com/vavallee/tallyfin/internal/auth"
)

var _ auth.TokenStore = (*Accounts)(nil)

// CreateToken implements auth.TokenStore.
func (a *Accounts) CreateToken(context.Context, auth.NewToken) (int64, error) { return 0, nil }

// Token implements auth.TokenStore.
func (a *Accounts) Token(context.Context, string) (auth.StoredToken, error) {
	return auth.StoredToken{}, nil
}

// TouchToken implements auth.TokenStore.
func (a *Accounts) TouchToken(context.Context, int64, time.Time, netip.Addr, time.Duration) error {
	return nil
}

// Tokens implements auth.TokenStore.
func (a *Accounts) Tokens(context.Context, int64) ([]auth.Token, error) { return nil, nil }

// RevokeToken implements auth.TokenStore.
func (a *Accounts) RevokeToken(context.Context, int64, int64, time.Time) error { return nil }
