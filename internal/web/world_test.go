package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
	"github.com/vavallee/tallyfin/internal/serversync"
	"github.com/vavallee/tallyfin/internal/settings"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
	"github.com/vavallee/tallyfin/internal/web"
)

const password = "correct horse battery"

// world is the real router, sign-in service and database.
type world struct {
	t      *testing.T
	owner  *pgxpool.Pool // the database owner, for setting up and looking
	deps   web.Deps
	router *inbound.Router
	ids    map[string]int64 // accounts by role
	store  *store.Accounts
	tokens map[string]string // minted, by caller name
	clock  *clock
}

// clock is the limiters' clock. It moves on by step before each request, by
// default far enough that no limit is met; a test of a limit sets step to zero.
type clock struct {
	mu   sync.Mutex
	at   time.Time
	step time.Duration
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) tick() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(c.step)
}

// registerer is the registry the test also gathers from.
func registerer(deps web.Deps) prometheus.Registerer {
	if registry, ok := deps.Metrics.(*prometheus.Registry); ok {
		return registry
	}
	return nil
}

type option func(*auth.Config)

// emptyWorld has no account yet.
func emptyWorld(t *testing.T, deps web.Deps, options ...option) *world {
	t.Helper()
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	app := schema.Pool(t, testdb.RoleApp)
	ring, err := mac.NewRing([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	w := &world{
		t: t, owner: schema.Pool(t, testdb.RoleOwner), ids: map[string]int64{},
		store: store.NewAccounts(app), tokens: map[string]string{},
		clock: &clock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), step: time.Hour},
	}
	config := auth.Config{
		Store: w.store, Keys: ring,
		Hasher: auth.NewHasher(auth.Params{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1}),
	}
	for _, apply := range options {
		apply(&config)
	}
	deps.Audit = audit.NewRecorder(store.NewAudit(app), deps.Logger, w.clock.now)
	config.Audit = deps.Audit
	deps.Auth = auth.New(config)
	deps.Now = w.clock.now
	secrets, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: bytes.Repeat([]byte("k"), 32)})
	if err != nil {
		t.Fatal(err)
	}
	if deps.Settings, err = settings.New(testDefinitions(), store.NewSettings(app), secrets); err != nil {
		t.Fatal(err)
	}
	manager, err := outbound.NewManager(outbound.ManagerConfig{
		Registry: store.NewUpstreams(app), States: store.NewUpstreams(app), Secrets: secrets, MACs: ring,
		Events: audit.Upstreams{Recorder: deps.Audit}, Version: "0.0.0", InstallID: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	deps.Servers = servers.New(store.NewServers(app), store.NewUpstreams(app), manager, secrets)
	deps.Sync = serversync.New(store.NewDirectory(app), deps.Servers, manager,
		func(ctx context.Context, dedupe string, payload []byte) (bool, error) {
			return store.NewJobs(app).Enqueue(ctx, jobs.NewJob{
				Kind: serversync.Kind, DedupeKey: dedupe, Payload: payload, MaxAttempts: 1, RunAfter: w.clock.now(),
			})
		})
	deps.Catalogue = catalogue.New(store.NewCatalogue(app), deps.Servers, manager,
		func(ctx context.Context, kind, dedupe string, payload []byte) (bool, error) {
			return store.NewJobs(app).Enqueue(ctx, jobs.NewJob{
				Kind: kind, DedupeKey: dedupe, Payload: payload, MaxAttempts: 1, RunAfter: w.clock.now(),
			})
		})
	deps.Regroup = func(ctx context.Context) (bool, error) {
		return store.NewJobs(app).Enqueue(ctx, jobs.NewJob{
			Kind: "history.regroup", DedupeKey: "history.regroup", MaxAttempts: 1, RunAfter: w.clock.now(),
		})
	}
	deps.History = store.NewHistory(app)
	deps.Statistics = store.NewHistory(app)
	w.deps = deps
	w.router, err = inbound.New(inbound.Config{
		Routes: web.Routes(deps), Logger: deps.Logger, AllowedHosts: []string{"stats.example"},
		SetupComplete: deps.Auth.SetupComplete, VerifyCSRF: deps.VerifyCSRF, Authenticate: deps.Authenticate,
		Now: w.clock.now, Audit: deps.RecordAudit, Metrics: registerer(deps),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return w
}

// newWorld has an owner, a viewer and a user.
func newWorld(t *testing.T, deps web.Deps, options ...option) *world {
	t.Helper()
	w := emptyWorld(t, deps, options...)
	token, err := w.deps.Auth.NewSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if w.ids["admin"], err = w.deps.Auth.CreateOwner(t.Context(), token, "owner", password); err != nil {
		t.Fatalf("CreateOwner: %v", err)
	}
	for _, role := range []string{"viewer", "user"} {
		w.ids[role] = w.account(role)
	}
	return w
}

// account adds an account with this role.
func (w *world) account(role string) int64 {
	w.t.Helper()
	var id int64
	err := w.owner.QueryRow(w.t.Context(), `insert into account (role, display_name) values ($1, $1) returning id`, role).Scan(&id)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// mint creates a stored token from a new session of the account.
func (w *world) mint(accountID int64, name string, scopes ...authz.Scope) (string, auth.Token) {
	w.t.Helper()
	signed, err := w.deps.Auth.StartSession(w.t.Context(), accountID, netip.Addr{})
	if err != nil {
		w.t.Fatal(err)
	}
	text, token, err := w.deps.Auth.CreateToken(w.t.Context(), signed.Token, auth.TokenSpec{Name: name, Scopes: scopes})
	if err != nil {
		w.t.Fatalf("CreateToken: %v", err)
	}
	return text, token
}

// tokenFor is the stored token a caller of callers() presents.
func (w *world) tokenFor(who string) string {
	w.t.Helper()
	if text, ok := w.tokens[who]; ok {
		return text
	}
	var text string
	switch who {
	case "demoted owner's token":
		// The first account cannot be demoted, so a second admin stands in.
		second := w.account("admin")
		text, _ = w.mint(second, who, authz.Scopes()...)
		if err := w.store.SetRole(w.t.Context(), second, authz.User); err != nil {
			w.t.Fatal(err)
		}
	case "revoked token":
		var token auth.Token
		text, token = w.mint(w.ids["admin"], who, authz.Scopes()...)
		if err := w.deps.Auth.RevokeToken(w.t.Context(), w.ids["admin"], token.ID); err != nil {
			w.t.Fatal(err)
		}
	case "expired token":
		var token auth.Token
		text, token = w.mint(w.ids["admin"], who, authz.Scopes()...)
		_, err := w.owner.Exec(w.t.Context(), `update api_token set expires_at = now() - interval '1 second' where id = $1`, token.ID)
		if err != nil {
			w.t.Fatal(err)
		}
	default:
		text, _ = w.mint(w.ids["admin"], who, authz.Scope(strings.TrimPrefix(who, "token ")))
	}
	w.tokens[who] = text
	return text
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// signedIn starts a session for the account with this role.
func (w *world) signedIn(role string) []*http.Cookie {
	w.t.Helper()
	signed, err := w.deps.Auth.StartSession(w.t.Context(), w.ids[role], netip.Addr{})
	if err != nil {
		w.t.Fatal(err)
	}
	name := "tallyfin_session"
	if w.deps.SecureCookie {
		name = "__Host-tallyfin_session"
	}
	return []*http.Cookie{{Name: name, Value: signed.Token}}
}

type request struct {
	method, path, body string
	cookies            []*http.Cookie
	header             map[string]string
	noCSRF             bool
	peer               string // the client address; httptest's when empty
}

func (w *world) request(c request) *httptest.ResponseRecorder {
	if c.method == "" {
		c.method = http.MethodGet
	}
	var body io.Reader
	if c.body != "" {
		body = strings.NewReader(c.body)
	}
	req := httptest.NewRequestWithContext(w.t.Context(), c.method, regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(c.path, "999999"), body)
	req.Host = "stats.example"
	if c.peer != "" {
		req.RemoteAddr = c.peer
	}
	if c.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, cookie := range c.cookies {
		req.AddCookie(cookie)
		if !c.noCSRF {
			req.Header.Set(web.CSRFHeader, w.deps.Auth.CSRFToken(cookie.Value))
		}
	}
	for name, value := range c.header {
		req.Header.Set(name, value)
	}
	out := httptest.NewRecorder()
	w.clock.tick()
	w.router.ServeHTTP(out, req)
	return out
}

// as calls a route as one of callers().
func (w *world) as(who, method, path string) *httptest.ResponseRecorder {
	w.t.Helper()
	c := request{method: method, path: path}
	switch who {
	case "anonymous":
	case "admin", "viewer", "user":
		c.cookies = w.signedIn(who) // a fresh one: signing out is a route too
	default:
		c.header = bearer(w.tokenFor(who))
	}
	return w.request(c)
}

func body(v map[string]string) string {
	encoded, _ := json.Marshal(v)
	return string(encoded)
}

func credentials(username, password string) string {
	return body(map[string]string{"username": username, "password": password})
}

func (w *world) signIn(username, password string) *httptest.ResponseRecorder {
	return w.request(request{method: http.MethodPost, path: "/api/v1/auth/sign-in", body: credentials(username, password)})
}

// logs collects what is logged, from any goroutine.
type logs struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
