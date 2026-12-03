package auth_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

const password = "correct horse battery"

var home = netip.MustParseAddr("192.0.2.7")

type fixture struct {
	service *auth.Service
	store   *store.Accounts
	pool    *pgxpool.Pool
	now     time.Time
	ctx     context.Context
}

func (f *fixture) advance(d time.Duration) { f.now = f.now.Add(d) }

func testRing(t *testing.T) *mac.Ring {
	t.Helper()
	ring, err := mac.NewRing([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return ring
}

func newFixture(t *testing.T, params auth.Params) *fixture {
	t.Helper()
	pool := testdb.New(t)
	f := &fixture{store: store.NewAccounts(pool), pool: pool, now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), ctx: t.Context()}
	f.service = auth.New(auth.Config{Store: f.store, Hasher: auth.NewHasher(params), Keys: testRing(t), Now: func() time.Time { return f.now }})
	return f
}

// owner creates the owner account and returns its id.
func (f *fixture) owner(t *testing.T) int64 {
	t.Helper()
	token, err := f.service.NewSetupToken(f.ctx)
	if err != nil || token == "" {
		t.Fatalf("NewSetupToken = %q, %v", token, err)
	}
	id, err := f.service.CreateOwner(f.ctx, token, "Owner", password)
	if err != nil || id == 0 {
		t.Fatalf("CreateOwner = %d, %v", id, err)
	}
	return id
}

func (f *fixture) signIn(t *testing.T) auth.Signed {
	t.Helper()
	signed, err := f.service.SignIn(f.ctx, "owner", password, home)
	if err != nil || signed.Token == "" {
		t.Fatalf("SignIn: %v", err)
	}
	return signed
}

func (f *fixture) alive(token string) bool {
	_, err := f.service.Authenticate(f.ctx, token)
	return err == nil
}

func (f *fixture) text(t *testing.T, query string) []string {
	t.Helper()
	var out []string
	rows, err := f.pool.Query(f.ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestSetup_OwnerNeedsTheCurrentToken(t *testing.T) {
	f := newFixture(t, cheap)
	before, _ := f.service.SetupComplete(f.ctx)
	first, _ := f.service.NewSetupToken(f.ctx)
	second, _ := f.service.NewSetupToken(f.ctx)

	for _, token := range []string{"", "wrong", first} {
		if _, err := f.service.CreateOwner(f.ctx, token, "owner", password); !errors.Is(err, auth.ErrSetupToken) {
			t.Errorf("token %q: %v", token, err)
		}
	}
	_, badName := f.service.CreateOwner(f.ctx, second, "no spaces", password)
	_, badPassword := f.service.CreateOwner(f.ctx, second, "owner", "short")
	_, err := f.service.CreateOwner(f.ctx, second, "owner", password)
	after, _ := f.service.SetupComplete(f.ctx)
	again, againErr := f.service.NewSetupToken(f.ctx)
	_, reuse := f.service.CreateOwner(f.ctx, second, "other", password)

	if before || !errors.Is(badName, auth.ErrUsername) || !errors.Is(badPassword, auth.ErrPasswordLength) || err != nil || !after {
		t.Errorf("before %v, name %v, password %v, create %v, after %v", before, badName, badPassword, err, after)
	}
	if again != "" || againErr != nil || !errors.Is(reuse, auth.ErrOwnerExists) && !errors.Is(reuse, auth.ErrSetupToken) {
		t.Errorf("after setup: token %q %v, reuse %v", again, againErr, reuse)
	}
}

func TestSetup_ConcurrentRequestsCreateOneOwner(t *testing.T) {
	f := newFixture(t, cheap)
	token, _ := f.service.NewSetupToken(f.ctx)
	results := make([]error, 50)
	var group sync.WaitGroup
	for i := range results {
		group.Go(func() { _, results[i] = f.service.CreateOwner(f.ctx, token, "owner", password) })
	}
	group.Wait()

	created := 0
	for _, err := range results {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, auth.ErrOwnerExists) && !errors.Is(err, auth.ErrSetupToken):
			t.Errorf("unexpected: %v", err)
		}
	}
	accounts := f.text(t, `select role || ' ' || is_owner::text from account`)
	if created != 1 || !slices.Equal(accounts, []string{"admin true"}) {
		t.Errorf("created %d, accounts %v", created, accounts)
	}
}

// The store alone must refuse a second owner, whatever the service checked.
func TestCreateOwner_IsOneConditionalInsert(t *testing.T) {
	f := newFixture(t, cheap)
	if _, err := f.store.CreateOwner(f.ctx, "first", "hash"); err != nil {
		t.Fatal(err)
	}

	_, err := f.store.CreateOwner(f.ctx, "second", "hash")

	if !errors.Is(err, auth.ErrOwnerExists) || len(f.text(t, `select subject from identity`)) != 1 {
		t.Errorf("second owner: %v", err)
	}
}

func TestSignIn_UsernameNormalisedBeforeLookup(t *testing.T) {
	f := newFixture(t, cheap)
	id := f.owner(t)

	for _, name := range []string{"owner", " OWNER ", "Ｏｗｎｅｒ"} {
		signed, err := f.service.SignIn(f.ctx, name, password, home)
		if err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		who, err := f.service.Authenticate(f.ctx, signed.Token)
		want := authz.Principal{AccountID: id, Role: authz.Admin, Owner: true, Method: authz.Session}
		if err != nil || who.AccountID != want.AccountID || who.Role != want.Role || !who.Owner || who.Method != authz.Session {
			t.Errorf("%q signed in as %+v, %v", name, who, err)
		}
	}
	if got := f.text(t, `select subject from identity`); !slices.Equal(got, []string{"owner"}) {
		t.Errorf("stored as %v", got)
	}
}

func TestSignIn_WrongNamePasswordAndDisabledLookTheSame(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	_, wrongPassword := f.service.SignIn(f.ctx, "owner", "not the password", home)
	_, unknown := f.service.SignIn(f.ctx, "nobody", password, home)
	_, unusable := f.service.SignIn(f.ctx, "no spaces", password, home)
	if _, err := f.pool.Exec(f.ctx, `update account set disabled = true`); err != nil {
		t.Fatal(err)
	}
	_, disabled := f.service.SignIn(f.ctx, "owner", password, home)

	for _, err := range []error{wrongPassword, unknown, unusable, disabled} {
		if !errors.Is(err, auth.ErrCredentials) {
			t.Errorf("%v", err)
		}
	}
}

func TestSignIn_RehashesWhenTheCostsChanged(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	raised := auth.New(auth.Config{
		Store: f.store, Keys: testRing(t),
		Hasher: auth.NewHasher(auth.Params{MemoryKiB: 8 * 1024, Iterations: 2, Parallelism: 1}),
	})

	_, first := raised.SignIn(f.ctx, "owner", password, home)
	hash := f.text(t, `select password_hash from identity`)
	_, second := raised.SignIn(f.ctx, "owner", password, home)

	if first != nil || second != nil || len(hash) != 1 || !strings.HasPrefix(hash[0], "argon2id$v=19$m=8192,t=2,p=1$") {
		t.Errorf("first %v, second %v, hash %v", first, second, hash)
	}
}

func TestSession_OnlyTheMACIsStored(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)

	signed := f.signIn(t)
	stored := f.text(t, `select encode(token_hmac, 'escape') || s::text from session s`)

	if len(signed.Token) < 40 || len(stored) != 1 || slices.ContainsFunc(stored, func(row string) bool {
		return row == "" || strings.Contains(row, signed.Token)
	}) || !signed.Expires.Equal(f.now.Add(auth.AbsoluteLifetime)) {
		t.Errorf("token %d chars, expires %v, stored %v", len(signed.Token), signed.Expires, stored)
	}
	for _, token := range []string{"", "nonsense", signed.Token + "x"} {
		if _, err := f.service.Authenticate(f.ctx, token); !errors.Is(err, auth.ErrNoSession) {
			t.Errorf("%q: %v", token, err)
		}
	}
}

func TestSession_IdleAndAbsoluteExpiry(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	idle, busy := f.signIn(t), f.signIn(t)

	f.advance(auth.IdleTimeout - time.Minute)
	if !f.alive(busy.Token) {
		t.Fatal("a session used within the idle timeout ended")
	}
	f.advance(2 * time.Minute)
	if f.alive(idle.Token) || !f.alive(busy.Token) {
		t.Error("idle expiry: the unused session lives or the used one died")
	}
	// Kept busy, it still ends at the absolute lifetime.
	for range 40 {
		if f.now.Add(6 * time.Hour).Before(busy.Expires) {
			f.advance(6 * time.Hour)
			if !f.alive(busy.Token) {
				t.Fatalf("ended early at %v", f.now)
			}
		}
	}
	f.now = busy.Expires
	if f.alive(busy.Token) {
		t.Error("alive at its absolute expiry")
	}
}

func TestSession_UseIsRecordedAtMostOnceAMinute(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	signed := f.signIn(t)
	seen := func() string { return f.text(t, `select last_seen_at::text from session`)[0] }
	start := seen()

	f.advance(30 * time.Second)
	f.alive(signed.Token)
	soon := seen()
	f.advance(time.Minute)
	f.alive(signed.Token)

	if soon != start || seen() == start {
		t.Errorf("start %s, after 30s %s, after 90s %s", start, soon, seen())
	}
}

func TestSession_SignOutEndsOnlyThatSession(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	one, two := f.signIn(t), f.signIn(t)

	err := f.service.SignOut(f.ctx, one.Token)

	if err != nil || f.alive(one.Token) || !f.alive(two.Token) {
		t.Errorf("SignOut: %v", err)
	}
}

func TestSession_RevokedOnPasswordChange(t *testing.T) {
	f := newFixture(t, cheap)
	id := f.owner(t)
	one, two := f.signIn(t), f.signIn(t)

	_, wrong := f.service.ChangePassword(f.ctx, id, "not the password", "a whole new password", home)
	_, short := f.service.ChangePassword(f.ctx, id, password, "short", home)
	stillAlive := f.alive(one.Token)
	fresh, err := f.service.ChangePassword(f.ctx, id, password, "a whole new password", home)

	if !errors.Is(wrong, auth.ErrCredentials) || !errors.Is(short, auth.ErrPasswordLength) || !stillAlive || err != nil {
		t.Fatalf("wrong %v, short %v, alive %v, change %v", wrong, short, stillAlive, err)
	}
	if f.alive(one.Token) || f.alive(two.Token) || !f.alive(fresh.Token) {
		t.Error("old sessions live, or the new one does not")
	}
	if _, err := f.service.SignIn(f.ctx, "owner", password, home); !errors.Is(err, auth.ErrCredentials) {
		t.Errorf("old password: %v", err)
	}
}

func TestSession_RevokedOnRoleChange(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	if _, err := f.pool.Exec(f.ctx, `insert into account (role, display_name) values ('viewer', 'v')`); err != nil {
		t.Fatal(err)
	}
	var viewer int64
	if err := f.pool.QueryRow(f.ctx, `select id from account where role = 'viewer'`).Scan(&viewer); err != nil {
		t.Fatal(err)
	}
	theirs, err := f.service.StartSession(f.ctx, viewer, home)
	if err != nil {
		t.Fatal(err)
	}
	mine := f.signIn(t)

	err = f.store.SetRole(f.ctx, viewer, authz.User)

	if err != nil || f.alive(theirs.Token) || !f.alive(mine.Token) {
		t.Errorf("SetRole: %v, theirs alive %v", err, f.alive(theirs.Token))
	}
}

func TestResetPassword_EnablesAndRevokes(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	signed := f.signIn(t)
	if _, err := f.pool.Exec(f.ctx, `update account set disabled = true`); err != nil {
		t.Fatal(err)
	}

	_, nobody := f.service.ResetPassword(f.ctx, "nobody", "a whole new password")
	revoked, err := f.service.ResetPassword(f.ctx, " Owner", "a whole new password")
	_, signIn := f.service.SignIn(f.ctx, "owner", "a whole new password", home)

	if !errors.Is(nobody, auth.ErrNoAccount) || err != nil || revoked.Revoked != 1 || signIn != nil || f.alive(signed.Token) {
		t.Errorf("nobody %v, reset %d %v, sign in %v", nobody, revoked, err, signIn)
	}
}

func TestCSRFToken_BelongsToOneSession(t *testing.T) {
	f := newFixture(t, cheap)
	f.owner(t)
	one, two := f.signIn(t), f.signIn(t)

	token := f.service.CSRFToken(one.Token)

	if token == "" || token == one.Token || !f.service.CSRFMatches(one.Token, token) ||
		f.service.CSRFMatches(two.Token, token) || f.service.CSRFMatches(one.Token, "") || f.service.CSRFMatches("", "") {
		t.Errorf("token %q", token)
	}
}

// C8: an unknown username must not answer faster than a wrong password. Skipped
// under the race detector, which distorts timing; the coverage job runs it.
func TestSignIn_UnknownUserTakesDummyHashTime(t *testing.T) {
	if raceEnabled {
		t.Skip("timing is not meaningful under the race detector")
	}
	f := newFixture(t, auth.DefaultParams)
	f.owner(t)
	// The names take turns, so that a change in the machine's load falls on all
	// of them, and the fastest call of each is compared: load only adds time.
	names := []string{"owner", "nobody", "no spaces"}
	fastest := map[string]time.Duration{}
	for range 7 {
		for _, name := range names {
			start := time.Now()
			_, _ = f.service.SignIn(f.ctx, name, "not the password", home)
			if taken := time.Since(start); fastest[name] == 0 || taken < fastest[name] {
				fastest[name] = taken
			}
		}
	}
	known, unknown, unusable := fastest["owner"], fastest["nobody"], fastest["no spaces"]

	for name, got := range map[string]time.Duration{"unknown": unknown, "unusable": unusable} {
		if got < known/2 || got > known*2 {
			t.Errorf("%s takes %v, a wrong password %v", name, got, known)
		}
	}
}
