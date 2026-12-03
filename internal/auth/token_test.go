package auth_test

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/domain/authz"
)

var tokenText = regexp.MustCompile(`^tfy_[A-Za-z0-9]{16}_[A-Za-z0-9_-]{43}$`)

var reading = auth.TokenSpec{Name: "grafana", Scopes: []authz.Scope{"stats:read", "history:read"}}

// mint creates a token from the session.
func (f *fixture) mint(t *testing.T, session string, spec auth.TokenSpec) (string, auth.Token) {
	t.Helper()
	text, token, err := f.service.CreateToken(f.ctx, session, spec)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	return text, token
}

func (f *fixture) accepts(text string) bool {
	_, err := f.service.AuthenticateToken(f.ctx, text, home)
	return err == nil
}

// member adds an account with this role and returns it with a session.
func (f *fixture) member(t *testing.T, role string) (int64, string) {
	t.Helper()
	var id int64
	err := f.pool.QueryRow(f.ctx, `insert into account (role, display_name) values ($1, $1) returning id`, role).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := f.service.StartSession(f.ctx, id, home)
	if err != nil {
		t.Fatal(err)
	}
	return id, signed.Token
}

func TestToken_ShownOnceStoredAsAMAC(t *testing.T) {
	f := newFixture(t, cheap)
	id := f.owner(t)

	text, token := f.mint(t, f.signIn(t).Token, reading)
	who, err := f.service.AuthenticateToken(f.ctx, text, home)

	stored := f.text(t, `select t::text from api_token t`)
	secret := text[strings.LastIndex(text, token.PublicID)+len(token.PublicID)+1:]
	if !tokenText.MatchString(text) || !strings.Contains(text, token.PublicID) || len(stored) != 1 || strings.Contains(stored[0], secret) {
		t.Errorf("token %q, stored %v", text, stored)
	}
	if err != nil || who.AccountID != id || who.Role != authz.Admin || who.Owner || who.Method != authz.Token || who.TokenID != token.ID ||
		!slices.Equal(who.Scopes, reading.Scopes) {
		t.Errorf("authenticated as %+v, %v", who, err)
	}
}

func TestToken_AnythingElseIsRefused(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	session := f.signIn(t).Token
	one, first := f.mint(t, session, reading)
	two, _ := f.mint(t, session, auth.TokenSpec{Name: "two", Scopes: reading.Scopes})
	swapped := auth.TokenPrefix + first.PublicID + two[strings.LastIndex(two, "_"):]

	for _, text := range []string{"", "tfy_", "tfy_x_y", one + "x", one[:len(one)-1], strings.TrimPrefix(one, "tfy_"), swapped, session} {
		if _, err := f.service.AuthenticateToken(f.ctx, text, home); !errors.Is(err, auth.ErrNoToken) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestToken_ExpiryDefaultsToNinetyDays(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	session := f.signIn(t).Token
	short, a := f.mint(t, session, auth.TokenSpec{Name: "a", Scopes: reading.Scopes, Days: 1})
	usual, b := f.mint(t, session, auth.TokenSpec{Name: "b", Scopes: reading.Scopes})
	forever, c := f.mint(t, session, auth.TokenSpec{Name: "c", Scopes: reading.Scopes, NeverExpires: true})
	if a.Expires == nil || !a.Expires.Equal(f.now.Add(24*time.Hour)) || b.Expires == nil ||
		!b.Expires.Equal(f.now.Add(90*24*time.Hour)) || c.Expires != nil {
		t.Fatalf("expiries %v, %v, %v", a.Expires, b.Expires, c.Expires)
	}

	f.advance(24 * time.Hour)
	afterADay := []bool{f.accepts(short), f.accepts(usual), f.accepts(forever)}
	f.advance(90 * 24 * time.Hour)
	afterNinety := []bool{f.accepts(usual), f.accepts(forever)}

	if !slices.Equal(afterADay, []bool{false, true, true}) || !slices.Equal(afterNinety, []bool{false, true}) {
		t.Errorf("after a day %v, after ninety more %v", afterADay, afterNinety)
	}
}

func TestToken_SpecIsValidated(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	session := f.signIn(t).Token
	f.mint(t, session, reading)
	scopes := reading.Scopes
	for name, c := range map[string]struct {
		spec auth.TokenSpec
		want error
	}{
		"no name":        {auth.TokenSpec{Name: "  ", Scopes: scopes}, auth.ErrTokenName},
		"long name":      {auth.TokenSpec{Name: strings.Repeat("a", 65), Scopes: scopes}, auth.ErrTokenName},
		"control chars":  {auth.TokenSpec{Name: "a\nb", Scopes: scopes}, auth.ErrTokenName},
		"taken":          {auth.TokenSpec{Name: " grafana ", Scopes: scopes}, auth.ErrTokenNameTaken},
		"no scopes":      {auth.TokenSpec{Name: "x"}, auth.ErrTokenScopes},
		"unknown scope":  {auth.TokenSpec{Name: "x", Scopes: []authz.Scope{"stats:reed"}}, auth.ErrTokenScopes},
		"any":            {auth.TokenSpec{Name: "x", Scopes: []authz.Scope{authz.AnyToken}}, auth.ErrTokenScopes},
		"negative days":  {auth.TokenSpec{Name: "x", Scopes: scopes, Days: -1}, auth.ErrTokenExpiry},
		"too many days":  {auth.TokenSpec{Name: "x", Scopes: scopes, Days: 3651}, auth.ErrTokenExpiry},
		"days and never": {auth.TokenSpec{Name: "x", Scopes: scopes, Days: 1, NeverExpires: true}, auth.ErrTokenExpiry},
	} {
		if _, _, err := f.service.CreateToken(f.ctx, session, c.spec); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestToken_ScopesAreBoundedByTheRole(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	_, viewer := f.member(t, "viewer")

	_, _, write := f.service.CreateToken(f.ctx, viewer, auth.TokenSpec{Name: "w", Scopes: []authz.Scope{"settings:write"}})
	_, _, read := f.service.CreateToken(f.ctx, viewer, auth.TokenSpec{Name: "r", Scopes: []authz.Scope{"settings:read"}})

	if !errors.Is(write, auth.ErrTokenScopes) || read != nil {
		t.Errorf("write %v, read %v", write, read)
	}
}

func TestToken_FollowsTheAccountsCurrentRoleAndState(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	id, session := f.member(t, "admin")
	text, _ := f.mint(t, session, auth.TokenSpec{Name: "x", Scopes: authz.Scopes()})

	if err := f.store.SetRole(f.ctx, id, authz.User); err != nil {
		t.Fatal(err)
	}
	demoted, err := f.service.AuthenticateToken(f.ctx, text, home)
	if _, execErr := f.pool.Exec(f.ctx, `update account set disabled = true where id = $1`, id); execErr != nil {
		t.Fatal(execErr)
	}

	if err != nil || demoted.Role != authz.User || f.accepts(text) {
		t.Errorf("demoted %+v %v, accepted while disabled %v", demoted, err, f.accepts(text))
	}
}

func TestToken_RevocationIsCheckedOnEveryUse(t *testing.T) {
	f := newFixture(t, cheap)
	owner := f.owner(t)
	other, _ := f.member(t, "viewer")
	session := f.signIn(t).Token
	text, token := f.mint(t, session, reading)
	f.accepts(text)

	notMine := f.service.RevokeToken(f.ctx, other, token.ID)
	err := f.service.RevokeToken(f.ctx, owner, token.ID)
	again := f.service.RevokeToken(f.ctx, owner, token.ID)
	listed, _ := f.service.Tokens(f.ctx, owner)

	if !errors.Is(notMine, auth.ErrNoToken) || err != nil || !errors.Is(again, auth.ErrNoToken) || f.accepts(text) || len(listed) != 0 {
		t.Errorf("other %v, revoke %v, again %v, accepted %v, listed %v", notMine, err, again, f.accepts(text), listed)
	}
	if _, _, err := f.service.CreateToken(f.ctx, session, reading); err != nil {
		t.Errorf("a revoked token's name cannot be used again: %v", err)
	}
}

func TestToken_LastUsedWrittenAtMostOncePerMinute(t *testing.T) {
	f := newFixture(t, cheap)
	owner := f.owner(t)
	text, _ := f.mint(t, f.signIn(t).Token, reading)
	used := func() (time.Time, netip.Addr) {
		tokens, err := f.service.Tokens(f.ctx, owner)
		if err != nil || len(tokens) != 1 {
			t.Fatalf("Tokens = %v, %v", tokens, err)
		}
		if tokens[0].LastUsed == nil {
			return time.Time{}, netip.Addr{}
		}
		return *tokens[0].LastUsed, tokens[0].LastUsedAddress
	}
	never, _ := used()
	f.accepts(text)
	first, from := used()
	f.advance(59 * time.Second)
	_, _ = f.service.AuthenticateToken(f.ctx, text, netip.MustParseAddr("198.51.100.9"))
	soon, soonFrom := used()
	f.advance(time.Second)
	_, _ = f.service.AuthenticateToken(f.ctx, text, netip.MustParseAddr("198.51.100.9"))
	later, laterFrom := used()

	if !never.IsZero() || !first.Equal(f.now.Add(-time.Minute)) || from != home || !soon.Equal(first) || soonFrom != home ||
		!later.Equal(f.now) || laterFrom == home {
		t.Errorf("never %v; first %v %v; soon %v %v; later %v %v", never, first, from, soon, soonFrom, later, laterFrom)
	}
}

func TestToken_GlobalDisableRefusesAll(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	session := f.signIn(t).Token
	text, _ := f.mint(t, session, reading)
	off := auth.New(auth.Config{Store: f.store, Keys: testRing(t), Hasher: auth.NewHasher(cheap), TokensDisabled: true})

	_, use := off.AuthenticateToken(f.ctx, text, home)
	_, _, mint := off.CreateToken(f.ctx, session, auth.TokenSpec{Name: "y", Scopes: reading.Scopes})

	if !errors.Is(use, auth.ErrNoToken) || !errors.Is(mint, auth.ErrTokensDisabled) || !f.accepts(text) {
		t.Errorf("use %v, mint %v", use, mint)
	}
}

func TestToken_NeedsALiveSession(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	session := f.signIn(t).Token
	if err := f.service.SignOut(f.ctx, session); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{session, "", "nonsense"} {
		if _, _, err := f.service.CreateToken(f.ctx, bad, reading); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// A reset is what an operator does when someone else may be in the account.
func TestResetPassword_RevokesTokensAChangeKeepsThem(t *testing.T) {
	f := newFixture(t, cheap)
	id := f.owner(t)
	text, _ := f.mint(t, f.signIn(t).Token, reading)

	if _, err := f.service.ChangePassword(f.ctx, id, password, "a whole new password", home); err != nil {
		t.Fatal(err)
	}
	afterChange := f.accepts(text)
	reset, err := f.service.ResetPassword(f.ctx, "owner", "set by the operator")

	if !afterChange || err != nil || reset.Tokens != 1 || f.accepts(text) {
		t.Errorf("after change %v, reset %+v %v", afterChange, reset, err)
	}
}

// A token being minted while the operator resets the account must not survive.
func TestToken_MintOvertakenByAResetIsNotStored(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	session := f.signIn(t).Token
	store := &meanwhile{Store: f.store, then: func() {
		if _, err := f.service.ResetPassword(f.ctx, "owner", "set by the operator"); err != nil {
			t.Error(err)
		}
	}}
	slow := auth.New(auth.Config{Store: store, Keys: testRing(t), Hasher: auth.NewHasher(cheap)})

	_, _, err := slow.CreateToken(f.ctx, session, reading)

	if stored := f.text(t, `select name from api_token`); !errors.Is(err, auth.ErrNoSession) || len(stored) != 0 {
		t.Errorf("mint %v, stored %v", err, stored)
	}
}

// An account's tokens are listed in one page, so their number is bounded, also
// when several are asked for at once.
func TestToken_NumberPerAccountIsBounded(t *testing.T) {
	f := newFixture(t, cheap)
	owner := f.owner(t)
	session := f.signIn(t).Token
	results := make(chan error, auth.MaxTokens+5)
	for i := range cap(results) {
		go func() {
			_, _, err := f.service.CreateToken(f.ctx, session, auth.TokenSpec{Name: fmt.Sprint(i), Scopes: reading.Scopes})
			results <- err
		}()
	}
	refused := 0
	for range cap(results) {
		if err := <-results; errors.Is(err, auth.ErrTooManyTokens) {
			refused++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	listed, err := f.service.Tokens(f.ctx, owner)
	if err != nil || len(listed) != auth.MaxTokens || refused != 5 {
		t.Fatalf("listed %d, refused %d, %v", len(listed), refused, err)
	}

	if err := f.service.RevokeToken(f.ctx, owner, listed[0].ID); err != nil {
		t.Fatal(err)
	}
	f.mint(t, session, auth.TokenSpec{Name: "after a revocation", Scopes: reading.Scopes})
}
