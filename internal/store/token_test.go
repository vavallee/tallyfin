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

func TestAccounts_Tokens(t *testing.T) {
	ctx := t.Context()
	accounts := store.NewAccounts(testdb.New(t))
	owner, err := accounts.CreateOwner(ctx, "owner", "hash")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	session := mac.Sum{KeyID: "k", MAC: []byte{1}}
	version := int64(0)
	err = accounts.CreateSession(ctx, auth.NewSession{
		Token: session, AccountID: owner, Created: now, Expires: now.Add(time.Hour), PasswordVersion: &version,
	})
	if err != nil {
		t.Fatal(err)
	}
	spec := auth.NewToken{
		Session: session, Secret: mac.Sum{KeyID: "k", MAC: []byte{2}}, PublicID: "abc", Name: "n",
		Scopes: []authz.Scope{"stats:read"}, Created: now,
	}

	id, createErr := accounts.CreateToken(ctx, spec)
	taken := spec
	taken.PublicID = "def"
	_, takenErr := accounts.CreateToken(ctx, taken)
	noSession := spec
	noSession.Session.MAC = []byte{3}
	_, sessionErr := accounts.CreateToken(ctx, noSession)
	touchErr := accounts.TouchToken(ctx, id, now, netip.Addr{}, time.Minute)
	stored, readErr := accounts.Token(ctx, "abc")
	_, missing := accounts.Token(ctx, "zzz")
	listed, listErr := accounts.Tokens(ctx, owner)
	revokeErr := accounts.RevokeToken(ctx, owner, id, now)
	revoked, _ := accounts.Token(ctx, "abc")
	again := accounts.RevokeToken(ctx, owner, id, now)

	if createErr != nil || !errors.Is(takenErr, auth.ErrTokenNameTaken) || !errors.Is(sessionErr, auth.ErrNoSession) {
		t.Errorf("create %v, taken %v, no session %v", createErr, takenErr, sessionErr)
	}
	if touchErr != nil || readErr != nil || stored.ID != id || stored.Revoked || stored.Expires != nil ||
		stored.Account.ID != owner || stored.Account.Role != authz.Admin || !stored.Account.Owner {
		t.Errorf("stored %+v, %v %v", stored, touchErr, readErr)
	}
	if !errors.Is(missing, auth.ErrNoToken) || listErr != nil || len(listed) != 1 || listed[0].LastUsed == nil ||
		listed[0].LastUsedAddress.IsValid() {
		t.Errorf("missing %v, listed %+v %v", missing, listed, listErr)
	}
	if revokeErr != nil || !revoked.Revoked || !errors.Is(again, auth.ErrNoToken) {
		t.Errorf("revoke %v, %v, again %v", revokeErr, revoked.Revoked, again)
	}
}
