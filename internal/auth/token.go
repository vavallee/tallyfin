package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// The limits of a token.
const (
	DefaultTokenDays = 90
	MaxTokenDays     = 3650
	MaxTokenName     = 64
	MaxTokens        = 50 // live tokens of one account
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
	ErrTooManyTokens  = errors.New("the account has the most tokens it may; revoke one")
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
	// CreateToken returns ErrNoSession, ErrTokenNameTaken or
	// ErrTooManyTokens.
	CreateToken(ctx context.Context, token NewToken) (int64, error)
	// Token returns ErrNoToken.
	Token(ctx context.Context, publicID string) (StoredToken, error)
	// TouchToken records use, at most once per resolution. newAddress reports
	// that this recorded an address other than the one recorded before.
	TouchToken(ctx context.Context, id int64, now time.Time, from netip.Addr, resolution time.Duration) (newAddress bool, err error)
	// Tokens lists an account's tokens that are not revoked, newest first.
	Tokens(ctx context.Context, accountID int64) ([]Token, error)
	// RevokeToken returns ErrNoToken unless the account has the token.
	RevokeToken(ctx context.Context, accountID, id int64, now time.Time) error
}

const (
	publicIDLength = 16
	day            = 24 * time.Hour
)

// CreateToken mints a token for the account signed in with the session, and
// returns the one copy of its text there will ever be. Only a session can do
// this: a token cannot make another.
func (s *Service) CreateToken(ctx context.Context, sessionToken string, spec TokenSpec) (string, Token, error) {
	if s.cfg.TokensDisabled {
		return "", Token{}, ErrTokensDisabled
	}
	owner, err := s.Authenticate(ctx, sessionToken)
	if err != nil {
		return "", Token{}, err
	}
	now := s.cfg.Now()
	token, err := describe(spec, owner.Role, now)
	if err != nil {
		return "", Token{}, err
	}
	secret := randomToken()
	token.PublicID = rand.Text()[:publicIDLength]
	token.ID, err = s.cfg.Store.CreateToken(ctx, NewToken{
		Session: s.sessionSum(sessionToken), Secret: s.tokenSum(secret), PublicID: token.PublicID,
		Name: token.Name, Scopes: token.Scopes, Created: now, Expires: token.Expires,
	})
	if err != nil {
		return "", Token{}, err
	}
	return TokenPrefix + token.PublicID + "_" + secret, token, nil
}

// describe checks a spec against the role of who asks.
func describe(spec TokenSpec, role authz.Role, now time.Time) (Token, error) {
	name := strings.TrimSpace(spec.Name)
	if name == "" || utf8.RuneCountInString(name) > MaxTokenName || strings.ContainsFunc(name, unicode.IsControl) {
		return Token{}, ErrTokenName
	}
	grantable := authz.Grantable(role)
	if len(spec.Scopes) == 0 || slices.ContainsFunc(spec.Scopes, func(s authz.Scope) bool { return !slices.Contains(grantable, s) }) {
		return Token{}, ErrTokenScopes
	}
	expires, err := expiry(spec, now)
	return Token{Name: name, Scopes: slices.Clone(spec.Scopes), Created: now, Expires: expires}, err
}

func expiry(spec TokenSpec, now time.Time) (*time.Time, error) {
	days := spec.Days
	switch {
	case days < 0, days > MaxTokenDays, spec.NeverExpires && days != 0:
		return nil, ErrTokenExpiry
	case spec.NeverExpires:
		return nil, nil
	case days == 0:
		days = DefaultTokenDays
	}
	at := now.Add(time.Duration(days) * day)
	return &at, nil
}

// AuthenticateToken returns who holds the token, and records its use. Nothing
// is cached, so a revocation takes effect on the next request.
func (s *Service) AuthenticateToken(ctx context.Context, text string, from netip.Addr) (authz.Principal, error) {
	// The secret's alphabet includes the separator, so split from the left.
	rest, prefixed := strings.CutPrefix(text, TokenPrefix)
	publicID, secret, parted := strings.Cut(rest, "_")
	if s.cfg.TokensDisabled || !prefixed || !parted || len(publicID) != publicIDLength || secret == "" {
		return authz.Principal{}, ErrNoToken
	}
	stored, err := s.cfg.Store.Token(ctx, publicID)
	if err != nil {
		return authz.Principal{}, err
	}
	now := s.cfg.Now()
	expired := stored.Expires != nil && !now.Before(*stored.Expires)
	if !s.cfg.Keys.Verify(mac.Tokens, []byte(secret), stored.Secret) || stored.Revoked || stored.Account.Disabled || expired {
		return authz.Principal{}, ErrNoToken
	}
	if err := s.recordUse(ctx, stored, now, from); err != nil {
		return authz.Principal{}, err
	}
	// Never the owner: what only the owner may do needs the owner signed in.
	return authz.Principal{
		AccountID: stored.Account.ID, Role: stored.Account.Role, Method: authz.Token, Scopes: stored.Scopes,
		TokenID: stored.ID,
	}, nil
}

// recordUse notes when and from where a token was used, and audits the first
// use from an address other than the one last recorded.
func (s *Service) recordUse(ctx context.Context, token StoredToken, now time.Time, from netip.Addr) error {
	newAddress, err := s.cfg.Store.TouchToken(ctx, token.ID, now, from, useResolution)
	if err != nil || !newAddress {
		return err
	}
	s.cfg.Audit.Record(ctx, audit.Event{
		Action: audit.TokenNewAddress, Outcome: audit.Success, AccountID: token.Account.ID, TokenID: token.ID,
		Method: string(authz.Token), Address: from, Target: "token " + strconv.FormatInt(token.ID, 10),
	})
	return nil
}

// Tokens lists an account's tokens.
func (s *Service) Tokens(ctx context.Context, accountID int64) ([]Token, error) {
	return s.cfg.Store.Tokens(ctx, accountID)
}

// RevokeToken ends a token of the account.
func (s *Service) RevokeToken(ctx context.Context, accountID, id int64) error {
	return s.cfg.Store.RevokeToken(ctx, accountID, id, s.cfg.Now())
}

func (s *Service) tokenSum(secret string) mac.Sum { return s.cfg.Keys.Sum(mac.Tokens, []byte(secret)) }
