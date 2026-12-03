package inbound_test

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

func selfPost(path string) inbound.Route {
	return inbound.Route{Method: http.MethodPost, Path: path, Handle: ok, Data: authz.NoData,
		Roles: []authz.Role{authz.Viewer}, Self: true}
}

func TestSetupGate_OnlyMarkedRoutesAnswerUntilSetupCompletes(t *testing.T) {
	complete, asked := false, false
	r := router(t, inbound.Config{
		SetupComplete: func(context.Context) (bool, error) { return complete, nil },
		Authenticate: func(*http.Request) (authz.Principal, error) {
			asked = true
			return principals["admin"], nil
		},
		Routes: []inbound.Route{
			{Method: http.MethodGet, Path: "/api/v1/setup", Handle: ok, DuringSetup: true},
			get("/x", ok),
		},
	})

	expectProblem(t, serve(r, call{}), http.StatusConflict, "setup_required")
	open := serve(r, call{target: "/api/v1/setup"})
	askedDuringSetup := asked
	complete = true
	after := serve(r, call{})

	if open.Code != http.StatusOK || askedDuringSetup || after.Code != http.StatusOK {
		t.Errorf("setup route %d, authenticated %v, after %d", open.Code, askedDuringSetup, after.Code)
	}
}

func TestSetupGate_UnknownStateIsAnErrorNotOpen(t *testing.T) {
	r := router(t, inbound.Config{SetupComplete: func(context.Context) (bool, error) { return false, errors.New("down") }})

	expectProblem(t, serve(r, call{}), http.StatusInternalServerError, "internal_error")
}

func TestCSRF_CookieUnsafeMethodWithoutHeaderRefused(t *testing.T) {
	ran := 0
	count := selfPost("/x")
	count.Handle = func(w http.ResponseWriter, req *http.Request) error { ran++; return ok(w, req) }
	r := router(t, inbound.Config{Authenticate: testAuthenticate, Routes: []inbound.Route{count, get("/x", ok)}})

	refused := serve(r, call{method: http.MethodPost, header: map[string]string{"X-Test-As": "admin", "X-Test-No-Csrf": "1"}})
	read := serve(r, call{header: map[string]string{"X-Test-As": "admin", "X-Test-No-Csrf": "1"}})
	allowed := serve(r, call{method: http.MethodPost, header: as("viewer")})

	expectProblem(t, refused, http.StatusForbidden, "csrf_failed")
	if read.Code != http.StatusOK || allowed.Code != http.StatusOK || ran != 1 {
		t.Errorf("read %d, allowed %d, ran %d", read.Code, allowed.Code, ran)
	}
}

func TestCSRF_WithoutAVerifierSessionsCannotChangeAnything(t *testing.T) {
	r, err := inbound.New(inbound.Config{
		Routes: []inbound.Route{selfPost("/x")}, AllowedHosts: []string{"stats.example"}, Authenticate: testAuthenticate,
	})
	if err != nil {
		t.Fatal(err)
	}

	expectProblem(t, serve(r, call{method: http.MethodPost, header: as("admin")}), http.StatusForbidden, "csrf_failed")
}

func TestCSRF_TokenRequestNeedsNoHeader(t *testing.T) {
	r := router(t, inbound.Config{Authenticate: testAuthenticate, Routes: []inbound.Route{
		{Method: http.MethodPost, Path: "/x", Handle: ok, Scope: "history:write", Data: authz.NoData},
	}})

	w := serve(r, call{method: http.MethodPost, header: map[string]string{
		"X-Test-As": "write token", "X-Test-No-Csrf": "1", "Origin": "https://other.example",
	}})

	if w.Code != http.StatusOK {
		t.Errorf("token = %d %s", w.Code, w.Body)
	}
}

// Unsafe requests from another site are refused even where there is no session
// to protect: setup and sign-in.
func TestCSRF_CrossOriginUnsafeRequestRefused(t *testing.T) {
	r := router(t, inbound.Config{
		PublicOrigin:   "https://stats.public.example",
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		Routes:         []inbound.Route{{Method: http.MethodPost, Path: "/api/v1/setup", Handle: ok}},
	})
	for name, c := range map[string]struct {
		peer   string
		header map[string]string
		want   int
	}{
		"no browser headers":    {want: 200},
		"same origin":           {header: map[string]string{"Origin": "http://stats.example"}, want: 200},
		"public origin":         {header: map[string]string{"Origin": "https://stats.public.example"}, want: 200},
		"browser says same":     {header: map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://rewritten.example"}, want: 200},
		"typed by the user":     {header: map[string]string{"Sec-Fetch-Site": "none"}, want: 200},
		"another origin":        {header: map[string]string{"Origin": "https://evil.example"}, want: 403},
		"another port":          {header: map[string]string{"Origin": "http://stats.example:81"}, want: 403},
		"opaque origin":         {header: map[string]string{"Origin": "null"}, want: 403},
		"cross site":            {header: map[string]string{"Sec-Fetch-Site": "cross-site"}, want: 403},
		"sibling host":          {header: map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "http://stats.example"}, want: 403},
		"forwarded by a proxy":  {peer: "10.0.0.2:1", header: map[string]string{"X-Forwarded-Host": "stats.example", "Origin": "https://stats.example"}, want: 200},
		"forged forwarded host": {peer: "192.0.2.1:1", header: map[string]string{"X-Forwarded-Host": "evil.example", "Origin": "https://evil.example"}, want: 403},
	} {
		w := serve(r, call{method: http.MethodPost, target: "/api/v1/setup", peer: c.peer, header: c.header})

		if w.Code != c.want {
			t.Errorf("%s: %d, want %d %s", name, w.Code, c.want, w.Body)
		}
	}
}

func TestRateLimit_PerAccountAndRoute(t *testing.T) {
	limited := selfPost("/x")
	limited.Limit = inbound.Limit{Requests: 2, Per: time.Hour}
	other := selfPost("/y")
	other.Limit = inbound.Limit{Requests: 2, Per: time.Hour}
	r := router(t, inbound.Config{Authenticate: testAuthenticate, Routes: []inbound.Route{limited, other}})
	do := func(who, target string) int {
		return serve(r, call{method: http.MethodPost, target: target, header: as(who)}).Code
	}

	first, second := do("admin", "/x"), do("admin", "/x")
	third := serve(r, call{method: http.MethodPost, header: as("admin")})

	expectProblem(t, third, http.StatusTooManyRequests, "rate_limited")
	wait, err := strconv.Atoi(third.Header().Get("Retry-After"))
	if err != nil || wait < 1 || wait > 3600 {
		t.Errorf("Retry-After = %q", third.Header().Get("Retry-After"))
	}
	if first != 200 || second != 200 || do("viewer", "/x") != 200 || do("admin", "/y") != 200 {
		t.Error("the limit is not per account and route")
	}
}

// Limits are keyed by account, so a route without one cannot have a limit yet:
// keys chosen by anonymous callers need a bounded table (M0.11).
func TestRateLimit_RefusedOnARouteWithoutAnAccount(t *testing.T) {
	_, err := inbound.New(inbound.Config{Routes: []inbound.Route{
		{Method: http.MethodPost, Path: "/api/v1/setup", Handle: ok, Limit: inbound.Limit{Requests: 1, Per: time.Hour}},
	}})

	if err == nil {
		t.Error("a limit on an unauthenticated route was accepted")
	}
}
