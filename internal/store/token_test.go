package store_test

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

var created = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// withSession is an owner with a session and a token not yet stored.
func withSession(t *testing.T) (*store.Accounts, int64, auth.NewToken) {
	t.Helper()
	accounts := store.NewAccounts(testdb.New(t))
	owner, err := accounts.CreateOwner(t.Context(), "owner", "hash")
	if err != nil {
		t.Fatal(err)
	}
	session := mac.Sum{KeyID: "k", MAC: []byte{1}}
	version := int64(0)
	err = accounts.CreateSession(t.Context(), auth.NewSession{
		Token: session, AccountID: owner, Created: created, Expires: created.Add(time.Hour), PasswordVersion: &version,
	})
	if err != nil {
		t.Fatal(err)
	}
	return accounts, owner, auth.NewToken{
		Session: session, Secret: mac.Sum{KeyID: "k", MAC: []byte{2}}, PublicID: "abc", Name: "n",
		Scopes: []authz.Scope{"stats:read"}, Created: created,
	}
}

func TestAccounts_CreateToken(t *testing.T) {
	ctx := t.Context()
	accounts, owner, spec := withSession(t)

	id, createErr := accounts.CreateToken(ctx, spec)
	taken := spec
	taken.PublicID = "def"
	_, takenErr := accounts.CreateToken(ctx, taken)
	noSession := spec
	noSession.Session.MAC = []byte{3}
	_, sessionErr := accounts.CreateToken(ctx, noSession)
	stored, readErr := accounts.Token(ctx, "abc")
	_, missing := accounts.Token(ctx, "zzz")

	if createErr != nil || !errors.Is(takenErr, auth.ErrTokenNameTaken) || !errors.Is(sessionErr, auth.ErrNoSession) {
		t.Errorf("create %v, taken %v, no session %v", createErr, takenErr, sessionErr)
	}
	want := auth.Account{ID: owner, Role: authz.Admin, Owner: true}
	if readErr != nil || stored.ID != id || stored.Revoked || stored.Expires != nil || stored.Account != want {
		t.Errorf("stored %+v, %v", stored, readErr)
	}
	if !errors.Is(missing, auth.ErrNoToken) {
		t.Errorf("missing %v", missing)
	}
}

func TestAccounts_TouchListAndRevokeToken(t *testing.T) {
	ctx := t.Context()
	accounts, owner, spec := withSession(t)
	id, err := accounts.CreateToken(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}

	from := netip.MustParseAddr("192.0.2.1")
	newFirst, firstErr := accounts.TouchToken(ctx, id, created, from, time.Minute)
	newSoon, soonErr := accounts.TouchToken(ctx, id, created, netip.Addr{}, time.Minute)
	newSame, sameErr := accounts.TouchToken(ctx, id, created.Add(time.Hour), from, time.Minute)
	newNone, noneErr := accounts.TouchToken(ctx, id, created.Add(2*time.Hour), netip.Addr{}, time.Minute)
	touchErr := errors.Join(firstErr, soonErr, sameErr, noneErr)
	listed, listErr := accounts.Tokens(ctx, owner)
	revokeErr := accounts.RevokeToken(ctx, owner, id, created)
	revoked, _ := accounts.Token(ctx, "abc")
	again := accounts.RevokeToken(ctx, owner, id, created)

	if touchErr != nil || listErr != nil || len(listed) != 1 || listed[0].LastUsed == nil || listed[0].LastUsedAddress.IsValid() ||
		!newFirst || newSoon || newSame || !newNone {
		t.Errorf("listed %+v, %v %v", listed, touchErr, listErr)
	}
	if revokeErr != nil || !revoked.Revoked || !errors.Is(again, auth.ErrNoToken) {
		t.Errorf("revoke %v, %v, again %v", revokeErr, revoked.Revoked, again)
	}
}
