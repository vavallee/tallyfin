package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/vavallee/tallyfin/internal/audit"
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
	// PasswordVersion changes when the password does, not when it is rehashed.
	PasswordVersion int64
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
	// PasswordVersion, when set, is the password the session was earned with:
	// the session is not created if it has changed since.
	PasswordVersion *int64
}

// PasswordChange replaces a password and revokes every session of the account.
type PasswordChange struct {
	AccountID int64
	Hash      string
	IfVersion *int64 // the password that was proven, when one was
	Enable    bool   // also enable a disabled account
	// RevokeTokens also revokes the account's API tokens.
	RevokeTokens bool
}

// Changed is what a PasswordChange did.
type Changed struct {
	Revoked, Version, Tokens int64 // sessions and tokens revoked
}

// Store keeps accounts, sessions, API tokens and the setup token.
type Store interface {
	TokenStore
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
	// Rehash replaces a hash made with old costs, unless the password has
	// changed since version.
	Rehash(ctx context.Context, accountID, version int64, passwordHash string) error
	// ChangePassword returns ErrCredentials when change.IfVersion is stale.
	ChangePassword(ctx context.Context, change PasswordChange) (Changed, error)
	// CreateSession returns ErrCredentials when its PasswordVersion is stale.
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
	// TokensDisabled refuses every API token and the minting of new ones.
	TokensDisabled bool
	// Audit records what happens outside a request that records itself.
	Audit *audit.Recorder
}

// Signed is a new session as its owner receives it.
type Signed struct {
	Token   string
	Expires time.Time
	// AccountID is set whenever the account is known, also when SignIn refuses
	// it, so that the refusal can be recorded against it.
	AccountID int64
}

const (
	tokenBytes = 32
	// useResolution is how stale a session's last use may be, so that most
	// requests write nothing.
	useResolution = time.Minute
)

// Service signs people in and out.
type Service struct {
	cfg Config
	// complete remembers that an owner exists; one is never removed.
	complete atomic.Bool
}

// New returns a Service.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{cfg: cfg}
}

// SetupComplete reports whether the owner account exists.
func (s *Service) SetupComplete(ctx context.Context) (bool, error) {
	if s.complete.Load() {
		return true, nil
	}
	exists, err := s.cfg.Store.OwnerExists(ctx)
	if err == nil && exists {
		s.complete.Store(true)
	}
	return exists, err
}

// NewSetupToken replaces the setup token and returns it, or "" when there is
// already an owner.
func (s *Service) NewSetupToken(ctx context.Context) (string, error) {
	if complete, err := s.SetupComplete(ctx); err != nil || complete {
		return "", err
	}
	token := randomToken()
	if err := s.cfg.Store.SetSetupToken(ctx, s.cfg.Keys.Sum(mac.Setup, []byte(token))); err != nil {
		return "", err
	}
	return token, nil
}

// CreateOwner creates the first account. The token is checked before anything
// costly is done for the caller.
func (s *Service) CreateOwner(ctx context.Context, setupToken, username, password string) (int64, error) {
	if complete, err := s.SetupComplete(ctx); err != nil {
		return 0, err
	} else if complete {
		return 0, ErrOwnerExists
	}
	want, err := s.cfg.Store.SetupToken(ctx)
	if err != nil {
		return 0, err
	}
	if setupToken == "" || !s.cfg.Keys.Verify(mac.Setup, []byte(setupToken), want) {
		return 0, ErrSetupToken
	}
	name, err := NormalizeUsername(username)
	if err != nil {
		return 0, err
	}
	hash, err := s.cfg.Hasher.Hash(ctx, password)
	if err != nil {
		return 0, err
	}
	return s.cfg.Store.CreateOwner(ctx, name, hash)
}

// SignIn starts a session for the account with this username and password. An
// unknown name, a wrong password and a disabled account are one answer, given
// after the same work (C8).
func (s *Service) SignIn(ctx context.Context, username, password string, from netip.Addr) (Signed, error) {
	account, err := s.lookup(ctx, username)
	if err != nil && !errors.Is(err, ErrNoAccount) {
		return Signed{}, err
	}
	refused := Signed{AccountID: account.ID}
	rehash, err := s.check(ctx, account, password)
	if err != nil {
		return refused, err
	}
	if rehash {
		if err := s.rehash(ctx, account, password); err != nil {
			return refused, err
		}
	}
	return s.start(ctx, account.ID, from, &account.PasswordVersion)
}

func (s *Service) lookup(ctx context.Context, username string) (Account, error) {
	name, err := NormalizeUsername(username)
	if err != nil {
		return Account{}, ErrNoAccount
	}
	return s.cfg.Store.LocalAccount(ctx, name)
}

// check verifies the password of an account, which is the zero Account when
// none was found.
func (s *Service) check(ctx context.Context, account Account, password string) (rehash bool, err error) {
	ok, rehash, err := s.cfg.Hasher.Verify(ctx, account.PasswordHash, password)
	if err != nil {
		return false, err
	}
	if !ok || account.Disabled {
		return false, ErrCredentials
	}
	return rehash, nil
}

// rehash stores the password under the current costs. A password accepted
// before today's length rules is left as it is.
func (s *Service) rehash(ctx context.Context, account Account, password string) error {
	hash, err := s.cfg.Hasher.Hash(ctx, password)
	switch {
	case errors.Is(err, ErrPasswordLength), errors.Is(err, ErrBusy):
		return nil // a later sign-in tries again
	case err != nil:
		return err
	}
	return s.cfg.Store.Rehash(ctx, account.ID, account.PasswordVersion, hash)
}

// StartSession starts a session for an account already proven.
func (s *Service) StartSession(ctx context.Context, accountID int64, from netip.Addr) (Signed, error) {
	return s.start(ctx, accountID, from, nil)
}

func (s *Service) start(ctx context.Context, accountID int64, from netip.Addr, version *int64) (Signed, error) {
	token, now := randomToken(), s.cfg.Now()
	expires := now.Add(AbsoluteLifetime)
	err := s.cfg.Store.CreateSession(ctx, NewSession{
		Token: s.sessionSum(token), AccountID: accountID, Address: from, Created: now, Expires: expires,
		PasswordVersion: version,
	})
	if err != nil {
		return Signed{}, err
	}
	return Signed{Token: token, Expires: expires, AccountID: accountID}, nil
}

// Authenticate returns who holds the session token.
func (s *Service) Authenticate(ctx context.Context, token string) (authz.Principal, error) {
	if token == "" {
		return authz.Principal{}, ErrNoSession
	}
	session, err := s.cfg.Store.Session(ctx, s.sessionSum(token))
	if err != nil {
		return authz.Principal{}, err
	}
	now := s.cfg.Now()
	if session.Revoked || session.Account.Disabled ||
		!now.Before(session.Expires) || !now.Before(session.LastSeen.Add(IdleTimeout)) {
		return authz.Principal{}, ErrNoSession
	}
	if err := s.cfg.Store.TouchSession(ctx, session.ID, now, useResolution); err != nil {
		return authz.Principal{}, err
	}
	return authz.Principal{
		AccountID: session.Account.ID, Role: session.Account.Role, Owner: session.Account.Owner, Method: authz.Session,
	}, nil
}

// SignOut ends the session.
func (s *Service) SignOut(ctx context.Context, token string) error {
	return s.cfg.Store.RevokeSession(ctx, s.sessionSum(token), s.cfg.Now())
}

// ChangePassword replaces an account's password, ends all its sessions and
// starts a new one.
func (s *Service) ChangePassword(ctx context.Context, accountID int64, current, replacement string, from netip.Addr) (Signed, error) {
	account, err := s.cfg.Store.AccountByID(ctx, accountID)
	if err != nil {
		return Signed{}, err
	}
	if _, err := s.check(ctx, account, current); err != nil {
		return Signed{}, err
	}
	hash, err := s.cfg.Hasher.Hash(ctx, replacement)
	if err != nil {
		return Signed{}, err
	}
	changed, err := s.cfg.Store.ChangePassword(ctx, PasswordChange{
		AccountID: accountID, Hash: hash, IfVersion: &account.PasswordVersion,
	})
	if err != nil {
		return Signed{}, err
	}
	return s.start(ctx, accountID, from, &changed.Version)
}

// ResetPassword sets a password without the old one, enables the account and
// ends all its sessions and tokens. It is for the operator at the command
// line.
func (s *Service) ResetPassword(ctx context.Context, username, replacement string) (Changed, error) {
	account, err := s.lookup(ctx, username)
	if err != nil {
		return Changed{}, err
	}
	hash, err := s.cfg.Hasher.Hash(ctx, replacement)
	if err != nil {
		return Changed{}, err
	}
	changed, err := s.cfg.Store.ChangePassword(ctx, PasswordChange{
		AccountID: account.ID, Hash: hash, Enable: true, RevokeTokens: true,
	})
	if err != nil {
		return Changed{}, err
	}
	s.cfg.Audit.Record(ctx, audit.Event{
		Action: audit.PasswordReset, Outcome: audit.Success, Method: "cli",
		Target: fmt.Sprintf("account %d, %d sessions ended, %d tokens revoked", account.ID, changed.Revoked, changed.Tokens),
	})
	return changed, nil
}

// CSRFToken is the value a browser sends back to show a request is its own. It
// is derived from the session token, which another site cannot read.
func (s *Service) CSRFToken(sessionToken string) string {
	return base64.RawURLEncoding.EncodeToString(s.cfg.Keys.Sum(mac.CSRF, []byte(sessionToken)).MAC)
}

// CSRFMatches reports whether presented is the CSRF token of the session.
func (s *Service) CSRFMatches(sessionToken, presented string) bool {
	return sessionToken != "" && hmac.Equal([]byte(presented), []byte(s.CSRFToken(sessionToken)))
}

func (s *Service) sessionSum(token string) mac.Sum {
	return s.cfg.Keys.Sum(mac.Sessions, []byte(token))
}

func randomToken() string {
	raw := make([]byte, tokenBytes)
	_, _ = rand.Read(raw) // crypto/rand.Read does not fail
	return base64.RawURLEncoding.EncodeToString(raw)
}
