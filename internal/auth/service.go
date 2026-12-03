package auth

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// How long a session lasts (docs/ARCHITECTURE.md 3.2).
const (
	IdleTimeout      = 12 * time.Hour
	AbsoluteLifetime = 7 * 24 * time.Hour
)

// The ways the service refuses.
var (
	ErrCredentials = errors.New("the username or password is not right")
	ErrNoSession   = errors.New("no such session")
	ErrSetupToken  = errors.New("the setup token is not valid")
	ErrOwnerExists = errors.New("an owner account already exists")
	ErrNoAccount   = errors.New("no such account")
)

// Account is an account that signs in with a password.
type Account struct {
	ID           int64
	Role         authz.Role
	Owner        bool
	Disabled     bool
	PasswordHash string
}

// Session is a stored session with the account it belongs to.
type Session struct {
	ID                int64
	Account           Account
	LastSeen, Expires time.Time
	Revoked           bool
}

// NewSession is a session to store. Only the MAC of its token is kept.
type NewSession struct {
	Token            mac.Sum
	AccountID        int64
	Address          netip.Addr
	Created, Expires time.Time
}

// Store keeps accounts, sessions and the setup token.
type Store interface {
	OwnerExists(ctx context.Context) (bool, error)
	SetSetupToken(ctx context.Context, token mac.Sum) error
	// SetupToken returns the zero Sum when there is none.
	SetupToken(ctx context.Context) (mac.Sum, error)
	// CreateOwner creates the owner and discards the setup token, or returns
	// ErrOwnerExists.
	CreateOwner(ctx context.Context, username, passwordHash string) (int64, error)
	// LocalAccount and AccountByID return ErrNoAccount.
	LocalAccount(ctx context.Context, username string) (Account, error)
	AccountByID(ctx context.Context, id int64) (Account, error)
	// Rehash replaces a hash made with old costs.
	Rehash(ctx context.Context, accountID int64, passwordHash string) error
	// ChangePassword replaces the hash, enables the account if enable is set,
	// and revokes every session, returning how many.
	ChangePassword(ctx context.Context, accountID int64, passwordHash string, enable bool) (int64, error)
	CreateSession(ctx context.Context, session NewSession) error
	// Session returns ErrNoSession.
	Session(ctx context.Context, token mac.Sum) (Session, error)
	// TouchSession records use, at most once per resolution.
	TouchSession(ctx context.Context, id int64, now time.Time, resolution time.Duration) error
	RevokeSession(ctx context.Context, token mac.Sum, now time.Time) error
}

// Config is what a Service is built from.
type Config struct {
	Store  Store
	Hasher *Hasher
	Keys   *mac.Ring
	Now    func() time.Time // time.Now when nil
}

// Signed is a new session as its owner receives it.
type Signed struct {
	Token   string
	Expires time.Time
}

// Service signs people in and out.
type Service struct{ cfg Config }

// New returns a Service.
func New(cfg Config) *Service { return &Service{cfg} }

// SetupComplete reports whether the owner account exists.
func (s *Service) SetupComplete(context.Context) (bool, error) { return false, nil }

// NewSetupToken replaces the setup token and returns it, or "" when there is
// already an owner.
func (s *Service) NewSetupToken(context.Context) (string, error) { return "", nil }

// CreateOwner creates the first account.
func (s *Service) CreateOwner(ctx context.Context, setupToken, username, password string) (int64, error) {
	return 0, nil
}

// SignIn starts a session for the account with this username and password.
func (s *Service) SignIn(ctx context.Context, username, password string, from netip.Addr) (Signed, error) {
	return Signed{}, nil
}

// StartSession starts a session for an account already proven.
func (s *Service) StartSession(ctx context.Context, accountID int64, from netip.Addr) (Signed, error) {
	return Signed{}, nil
}

// Authenticate returns who holds the session token.
func (s *Service) Authenticate(ctx context.Context, token string) (authz.Principal, error) {
	return authz.Principal{}, nil
}

// SignOut ends the session.
func (s *Service) SignOut(ctx context.Context, token string) error { return nil }

// ChangePassword replaces an account's password, ends all its sessions and
// starts a new one.
func (s *Service) ChangePassword(ctx context.Context, accountID int64, current, replacement string, from netip.Addr) (Signed, error) {
	return Signed{}, nil
}

// ResetPassword sets a password without the old one, enables the account and
// ends all its sessions, returning how many. It is for the operator at the
// command line.
func (s *Service) ResetPassword(ctx context.Context, username, replacement string) (int64, error) {
	return 0, nil
}

// CSRFToken is the value a browser sends back to show a request is its own.
func (s *Service) CSRFToken(sessionToken string) string { return "" }

// CSRFMatches reports whether presented is the CSRF token of the session.
func (s *Service) CSRFMatches(sessionToken, presented string) bool { return false }
