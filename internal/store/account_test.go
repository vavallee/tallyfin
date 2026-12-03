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

func TestAccounts_OwnerAndSetupToken(t *testing.T) {
	ctx := t.Context()
	accounts := store.NewAccounts(testdb.New(t))
	token := mac.Sum{KeyID: "k", MAC: []byte{1, 2}}

	none, noneErr := accounts.SetupToken(ctx)
	setErr := errors.Join(accounts.SetSetupToken(ctx, mac.Sum{KeyID: "old", MAC: []byte{9}}), accounts.SetSetupToken(ctx, token))
	stored, _ := accounts.SetupToken(ctx)
	before, _ := accounts.OwnerExists(ctx)
	id, createErr := accounts.CreateOwner(ctx, "owner", "hash")
	after, _ := accounts.OwnerExists(ctx)
	spent, _ := accounts.SetupToken(ctx)
	_, second := accounts.CreateOwner(ctx, "other", "hash")

	if noneErr != nil || none.KeyID != "" || setErr != nil || stored.KeyID != "k" || len(stored.MAC) != 2 {
		t.Errorf("token: none %v %v, set %v, stored %v", none, noneErr, setErr, stored)
	}
	if before || createErr != nil || !after || spent.KeyID != "" || !errors.Is(second, auth.ErrOwnerExists) {
		t.Errorf("owner: before %v, create %v, after %v, token %v, second %v", before, createErr, after, spent, second)
	}
}

func TestAccounts_LookupByNameAndID(t *testing.T) {
	ctx := t.Context()
	accounts := store.NewAccounts(testdb.New(t))
	id, createErr := accounts.CreateOwner(ctx, "owner", "hash")
	if createErr != nil {
		t.Fatal(createErr)
	}

	byName, nameErr := accounts.LocalAccount(ctx, "owner")
	byID, idErr := accounts.AccountByID(ctx, id)
	_, missing := accounts.LocalAccount(ctx, "nobody")
	want := auth.Account{ID: id, Role: authz.Admin, Owner: true, PasswordHash: "hash"}
	if nameErr != nil || idErr != nil || byName != want || byID != want || !errors.Is(missing, auth.ErrNoAccount) {
		t.Errorf("accounts %+v %+v, %v %v %v", byName, byID, nameErr, idErr, missing)
	}
}

func TestAccounts_PasswordVersionGuardsSessionsAndWrites(t *testing.T) {
	ctx := t.Context()
	accounts := store.NewAccounts(testdb.New(t))
	id, err := accounts.CreateOwner(ctx, "owner", "first")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Microsecond)
	old, stale := int64(0), int64(7)
	session := func(token byte, version *int64) auth.NewSession {
		return auth.NewSession{
			Token: mac.Sum{KeyID: "k", MAC: []byte{token}}, AccountID: id, Address: netip.MustParseAddr("192.0.2.1"),
			Created: now, Expires: now.Add(time.Hour), PasswordVersion: version,
		}
	}

	started := accounts.CreateSession(ctx, session(1, &old))
	refused := accounts.CreateSession(ctx, session(2, &stale))
	rehashed := accounts.Rehash(ctx, id, old, "second")
	_, staleChange := accounts.ChangePassword(ctx, auth.PasswordChange{AccountID: id, Hash: "no", IfVersion: &stale})
	changed, changeErr := accounts.ChangePassword(ctx, auth.PasswordChange{AccountID: id, Hash: "third", IfVersion: &old})
	lateRehash := accounts.Rehash(ctx, id, old, "second")
	account, _ := accounts.AccountByID(ctx, id)

	if started != nil || !errors.Is(refused, auth.ErrCredentials) || rehashed != nil || !errors.Is(staleChange, auth.ErrCredentials) {
		t.Errorf("start %v, stale start %v, rehash %v, stale change %v", started, refused, rehashed, staleChange)
	}
	if changeErr != nil || changed != (auth.Changed{Revoked: 1, Version: 1}) || lateRehash != nil || account.PasswordHash != "third" {
		t.Errorf("change %+v %v, hash %q", changed, changeErr, account.PasswordHash)
	}
}

func TestAccounts_SessionIsReadTouchedAndRevoked(t *testing.T) {
	ctx := t.Context()
	accounts := store.NewAccounts(testdb.New(t))
	id, err := accounts.CreateOwner(ctx, "owner", "hash")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Microsecond)
	token := mac.Sum{KeyID: "k", MAC: []byte{1}}
	if err := accounts.CreateSession(ctx, auth.NewSession{Token: token, AccountID: id, Created: now, Expires: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	read := func() auth.Session {
		s, err := accounts.Session(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := read()
	_ = accounts.TouchSession(ctx, first.ID, now.Add(time.Second), time.Minute)
	untouched := read().LastSeen
	_ = accounts.TouchSession(ctx, first.ID, now.Add(2*time.Minute), time.Minute)
	touched := read().LastSeen
	revokeErr := accounts.RevokeSession(ctx, token, now)
	_, unknown := accounts.Session(ctx, mac.Sum{KeyID: "other", MAC: []byte{1}})
	roleErr := accounts.SetRole(ctx, id, authz.Viewer)

	if !first.LastSeen.Equal(now) || !untouched.Equal(now) || !touched.Equal(now.Add(2*time.Minute)) || first.Revoked {
		t.Errorf("seen %v, %v, %v", first.LastSeen, untouched, touched)
	}
	if revokeErr != nil || !read().Revoked || !errors.Is(unknown, auth.ErrNoSession) || roleErr == nil {
		t.Errorf("revoke %v, unknown %v, demoting the owner %v", revokeErr, unknown, roleErr)
	}
}
