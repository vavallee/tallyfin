package auth_test

import (
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/store"
)

// audited rebuilds the fixture's service with a recorder over its database.
func (f *fixture) audited(t *testing.T) *audit.Recorder {
	t.Helper()
	r := audit.NewRecorder(store.NewAudit(f.pool), nil, func() time.Time { return f.now })
	f.service = auth.New(auth.Config{
		Store: f.store, Keys: testRing(t), Hasher: auth.NewHasher(cheap), Now: func() time.Time { return f.now }, Audit: r,
	})
	return r
}

func recorded(t *testing.T, r *audit.Recorder, action string) []audit.Event {
	t.Helper()
	all, err := r.List(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var found []audit.Event
	for _, e := range all {
		if e.Action == action {
			found = append(found, e)
		}
	}
	return found
}

func TestAudit_TokenUseFromANewAddress(t *testing.T) {
	f := newFixture(t, cheap)
	r := f.audited(t)
	owner := f.owner(t)
	text, token := f.mint(t, f.signIn(t).Token, reading)
	other := netip.MustParseAddr("198.51.100.9")
	use := func(from netip.Addr) {
		f.advance(time.Minute)
		if _, err := f.service.AuthenticateToken(f.ctx, text, from); err != nil {
			t.Fatal(err)
		}
	}

	use(home) // first use
	use(home)
	use(other)
	use(other)

	got := recorded(t, r, audit.TokenNewAddress)
	if len(got) != 2 || got[0].Address != other || got[1].Address != home || got[0].AccountID != owner ||
		got[0].TokenID != token.ID || got[0].Target != "token "+strconv.FormatInt(token.ID, 10) || got[0].Method != "token" {
		t.Errorf("events = %+v", got)
	}
}

func TestAudit_PasswordResetAtTheCommandLine(t *testing.T) {
	f := newFixture(t, cheap)
	r := f.audited(t)
	owner := f.owner(t)
	f.mint(t, f.signIn(t).Token, reading)

	if _, err := f.service.ResetPassword(f.ctx, "owner", "set by the operator"); err != nil {
		t.Fatal(err)
	}

	got := recorded(t, r, audit.PasswordReset)
	if len(got) != 1 || got[0].Method != "cli" || got[0].AccountID != 0 || got[0].Outcome != audit.Success ||
		got[0].Target != "account "+strconv.FormatInt(owner, 10)+", 1 sessions ended, 1 tokens revoked" {
		t.Errorf("events = %+v", got)
	}
}

func TestSignIn_NamesTheAccountItRefuses(t *testing.T) {
	f := newFixture(t, cheap)
	owner := f.owner(t)

	wrong, _ := f.service.SignIn(f.ctx, "owner", "not the password", home)
	unknown, _ := f.service.SignIn(f.ctx, "nobody", "not the password", home)

	if wrong.AccountID != owner || wrong.Token != "" || unknown.AccountID != 0 || f.signIn(t).AccountID != owner {
		t.Errorf("wrong %+v, unknown %+v", wrong, unknown)
	}
}
