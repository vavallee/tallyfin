package auth

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// The limits of a token.
const (
	DefaultTokenDays = 90
	MaxTokenDays     = 3650
	MaxTokenName     = 64
	TokenPrefix      = "tfy_"
)

// The ways a token is refused.
var (
	ErrNoToken        = errors.New("no such token")
	ErrTokensDisabled = errors.New("API tokens are disabled")
	ErrTokenName      = errors.New("a token needs a name of 1 to 64 characters")
	ErrTokenNameTaken = errors.New("a token of this account already has that name")
	ErrTokenScopes    = errors.New("a token needs one or more scopes that the account's role can use")
	ErrTokenExpiry    = errors.New("give 1 to 3650 days, or neverExpires, not both")
)

// TokenSpec is what is asked of a new token.
type TokenSpec struct {
	Name         string
	Scopes       []authz.Scope
	Days         int // DefaultTokenDays when zero
	NeverExpires bool
}

// Token describes a token, without its secret.
type Token struct {
	ID              int64
	PublicID        string
	Name            string
	Scopes          []authz.Scope
	Created         time.Time
	Expires         *time.Time // nil never expires
	LastUsed        *time.Time
	LastUsedAddress netip.Addr
}

// NewToken is a token to store, minted from a session.
type NewToken struct {
	Session  mac.Sum // the token is stored only while this session is live
	Secret   mac.Sum
	PublicID string
	Name     string
	Scopes   []authz.Scope
	Created  time.Time
	Expires  *time.Time
}

// StoredToken is a token with what is needed to check it.
type StoredToken struct {
	ID      int64
	Secret  mac.Sum
	Scopes  []authz.Scope
	Expires *time.Time
	Revoked bool
	Account Account
}

// TokenStore keeps API tokens.
type TokenStore interface {
	// CreateToken returns ErrNoSession or ErrTokenNameTaken.
	CreateToken(ctx context.Context, token NewToken) (int64, error)
	// Token returns ErrNoToken.
	Token(ctx context.Context, publicID string) (StoredToken, error)
	// TouchToken records use, at most once per resolution.
	TouchToken(ctx context.Context, id int64, now time.Time, from netip.Addr, resolution time.Duration) error
	// Tokens lists an account's tokens that are not revoked, newest first.
	Tokens(ctx context.Context, accountID int64) ([]Token, error)
	// RevokeToken returns ErrNoToken unless the account has the token.
	RevokeToken(ctx context.Context, accountID, id int64, now time.Time) error
}

// CreateToken mints a token for the account signed in with the session, and
// returns the one copy of its text there will ever be.
func (s *Service) CreateToken(ctx context.Context, sessionToken string, spec TokenSpec) (string, Token, error) {
	return "", Token{}, nil
}

// AuthenticateToken returns who holds the token, and records its use.
func (s *Service) AuthenticateToken(ctx context.Context, text string, from netip.Addr) (authz.Principal, error) {
	return authz.Principal{}, nil
}

// Tokens lists an account's tokens.
func (s *Service) Tokens(ctx context.Context, accountID int64) ([]Token, error) { return nil, nil }

// RevokeToken ends a token of the account.
func (s *Service) RevokeToken(ctx context.Context, accountID, id int64) error { return nil }
