package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/version"
	"github.com/vavallee/tallyfin/internal/web"
)

var admin = authz.Principal{AccountID: 1, Role: authz.Admin, Owner: true, Method: authz.Session}

// caller is one column of the security matrix.
type caller struct {
	principal authz.Principal
	rejected  bool // a credential that does not authenticate
}

// callers are every kind of caller. world.as gives each a real session or a
// stored token; principal says what that credential should amount to.
func callers() map[string]caller {
	all := map[string]caller{
		"anonymous":     {},
		"admin":         {principal: admin},
		"viewer":        {principal: authz.Principal{AccountID: 2, Role: authz.Viewer, Method: authz.Session}},
		"user":          {principal: authz.Principal{AccountID: 3, Role: authz.User, Method: authz.Session}},
		"revoked token": {rejected: true},
		"expired token": {rejected: true},
		"demoted owner's token": {principal: authz.Principal{
			AccountID: 1, Role: authz.User, Method: authz.Token, Scopes: authz.Scopes(),
		}},
	}
	for _, scope := range authz.Scopes() {
		all["token "+string(scope)] = caller{principal: authz.Principal{
			AccountID: 1, Role: authz.Admin, Method: authz.Token, Scopes: []authz.Scope{scope},
		}}
	}
	return all
}

// serveAs builds the real router over a fresh database with an owner.
func serveAs(t *testing.T, deps web.Deps) (*inbound.Router, func(who, method, path string) *httptest.ResponseRecorder) {
	t.Helper()
	w := newWorld(t, deps)
	return w.router, w.as
}

func deps() web.Deps {
	return web.Deps{Version: version.Info{Version: "1.2.3", Commit: "abc1234"}}
}

func TestRouter_EveryRouteInTableAndEveryRowRegistered(t *testing.T) {
	r, _ := serveAs(t, deps())
	var table []string
	for _, route := range web.Routes(deps()) {
		table = append(table, route.Method+" "+route.Path)
	}
	slices.Sort(table)

	registered := r.Registered()

	if len(table) == 0 || !slices.Equal(registered, table) {
		t.Errorf("registered %v\ntable      %v", registered, table)
	}
}

// expected states the rule a second time, from the declaration, so the matrix
// does not ask authz.Decide what authz.Decide should answer.
func expected(route inbound.Route, c caller) int {
	switch {
	case authz.Public(route.Method, route.Path):
		return http.StatusOK
	case c.rejected || c.principal.Role == "":
		return http.StatusUnauthorized
	case c.principal.Role != authz.Admin && !slices.Contains(route.Roles, c.principal.Role):
		return http.StatusForbidden
	case c.principal.Method == authz.Token &&
		(route.Scope == "" || route.Scope != authz.AnyToken && !slices.Contains(c.principal.Scopes, route.Scope)):
		return http.StatusForbidden
	}
	return http.StatusOK
}

func TestSecurityMatrix(t *testing.T) {
	_, call := serveAs(t, deps())

	for _, route := range web.Routes(deps()) {
		for name, c := range callers() {
			got := call(name, route.Method, route.Path).Code
			if got != http.StatusUnauthorized && got != http.StatusForbidden {
				got = http.StatusOK // allowed; what the handler answers is its own test
			}
			if want := expected(route, c); got != want {
				t.Errorf("%s %s as %s: %d, want %d", route.Method, route.Path, name, got, want)
			}
		}
	}
}

// The matrix follows the declarations, so this pins them: widening a route
// means editing this list.
func TestRoutes_PolicyIsPinned(t *testing.T) {
	want := map[string]string{ //nolint:gosec // G101: route names, not credentials
		"GET /api/v1/tokens":         "viewer,user  none",
		"POST /api/v1/tokens":        "viewer,user  none self",
		"DELETE /api/v1/tokens/{id}": "viewer,user  none self",
		"GET /healthz":               "public",
		"GET /readyz":                "public",
		"GET /api/v1/setup":          "public",
		"POST /api/v1/setup":         "public",
		"POST /api/v1/auth/sign-in":  "public",
		"POST /api/v1/auth/sign-out": "viewer,user  none self",
		"POST /api/v1/auth/password": "viewer,user  none self",
		"GET /api/v1/system/info":    "viewer,user * none",
		"GET /api/v1/me":             "viewer,user * none",
		"GET /api/v1/openapi.json":   "viewer,user * none",
		"GET /api/v1/audit":          "viewer audit:read all",
		"GET /api/v1/system/jobs":    "viewer settings:read none",
		"GET /api/v1/system/log":     "viewer settings:read none",
		"PUT /api/v1/system/log":     " settings:write none",
		"GET /metrics":               "viewer metrics:read none",
		"GET /api/v1/settings":       "viewer settings:read none",
		"PATCH /api/v1/settings":     " settings:write none",

		"GET /api/v1/servers":                     "viewer settings:read none",
		"GET /api/v1/servers/{id}":                "viewer settings:read none",
		"GET /api/v1/servers/{id}/status":         "viewer settings:read none",
		"POST /api/v1/servers":                    " servers:write none",
		"PATCH /api/v1/servers/{id}":              " servers:write none",
		"DELETE /api/v1/servers/{id}":             " servers:write none",
		"POST /api/v1/servers/{id}/test":          " servers:write none",
		"POST /api/v1/servers/{id}/sync":          " servers:write none",
		"POST /api/v1/libraries/{id}/resync":      " servers:write none",
		"POST /api/v1/maintenance/regroup":        " history:write none",
		"GET /api/v1/plays":                       "viewer,user history:read own",
		"GET /api/v1/home":                        "viewer,user stats:read none",
		"GET /api/v1/plays/{id}":                  "viewer,user history:read own",
		"GET /api/v1/stats/home":                  "viewer,user stats:read own",
		"GET /api/v1/users/{id}/stats":            "viewer,user stats:read own",
		"GET /api/v1/users/{id}/stats/players":    "viewer,user stats:read own",
		"GET /api/v1/libraries/{id}/stats":        "viewer,user stats:read own",
		"GET /api/v1/libraries/{id}/stats/users":  "viewer,user stats:read own",
		"GET /api/v1/items/{id}/stats":            "viewer,user stats:read own",
		"GET /api/v1/items/{id}/stats/users":      "viewer,user stats:read own",
		"GET /api/v1/stats/series":                "viewer,user stats:read own",
		"GET /api/v1/stats/top":                   "viewer,user stats:read own",
		"GET /api/v1/stats/concurrency":           "viewer,user stats:read own",
		"DELETE /api/v1/plays":                    " history:write none",
		"GET /api/v1/catalogue/ambiguous-matches": " catalogue:read none",

		"GET /api/v1/activity":                      "viewer,user activity:read own",
		"GET /api/v1/events":                        "viewer,user activity:read own",
		"GET /api/v1/activity/{id}/stream-info":     " activity:read all",
		"POST /api/v1/activity/{id}/stop":           " sessions:control all",
		"POST /api/v1/maintenance/close-open-plays": " sessions:control none",
		"GET /api/v1/images/{server}/{item}/{type}": "viewer,user catalogue:read own",
		"POST /api/v1/maintenance/clear-cache":      " settings:write none",
	}

	got := map[string]string{}
	for _, route := range web.Routes(deps()) {
		policy := "public"
		if !authz.Public(route.Method, route.Path) {
			var roles []string
			for _, role := range route.Roles {
				roles = append(roles, string(role))
			}
			policy = strings.Join(roles, ",") + " " + string(route.Scope) + " " + string(route.Data)
			if route.Self {
				policy += " self"
			}
		}
		got[route.Method+" "+route.Path] = policy
	}

	for route, policy := range got {
		if want[route] != policy {
			t.Errorf("%s is %q, pinned %q", route, policy, want[route])
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d routes, %d pinned", len(got), len(want))
	}
}

func TestPermitted_IsWhatDecideAllows(t *testing.T) {
	table := []inbound.Route{
		{Method: "GET", Path: "/healthz"},
		{Method: "GET", Path: "/own", Roles: []authz.Role{authz.User}, Scope: "history:read", Data: authz.OwnData},
		{Method: "PUT", Path: "/settings", Scope: "settings:write", Data: authz.NoData},
	}
	for name, want := range map[string][]string{
		"admin":                 {"/healthz", "/own", "/settings"},
		"user":                  {"/healthz", "/own"},
		"viewer":                {"/healthz"},
		"token settings:write":  {"/healthz", "/settings"},
		"demoted owner's token": {"/healthz", "/own"},
	} {
		var got []string
		for _, endpoint := range web.Permitted(callers()[name].principal, table) {
			got = append(got, endpoint.Path)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestMe_DescribesThePrincipal(t *testing.T) {
	_, call := serveAs(t, deps())

	w := call("token history:read", http.MethodGet, "/api/v1/me")
	var me struct {
		AccountID int64
		Role      string
		Owner     bool
		Method    string
		Scopes    []string
		Routes    []web.Endpoint
	}
	err := json.Unmarshal(w.Body.Bytes(), &me)

	want := web.Permitted(callers()["token history:read"].principal, web.Routes(deps()))
	if err != nil || w.Code != http.StatusOK || me.AccountID != 1 || me.Role != "admin" || me.Owner ||
		me.Method != "token" || !slices.Equal(me.Scopes, []string{"history:read"}) ||
		len(want) == 0 || !slices.Equal(me.Routes, want) {
		t.Errorf("me = %d %s (%v)", w.Code, w.Body, err)
	}
}

func TestMe_SessionHasAnEmptyScopeList(t *testing.T) {
	_, call := serveAs(t, deps())

	w := call("admin", http.MethodGet, "/api/v1/me")

	if !strings.Contains(w.Body.String(), `"scopes":[]`) {
		t.Errorf("me = %s", w.Body)
	}
}

// /me answers from the whole route table, not the part declared beside it.
func TestMe_ListsRoutesOfEveryGroup(t *testing.T) {
	_, call := serveAs(t, deps())

	body := call("admin", http.MethodGet, "/api/v1/me").Body.String()

	for _, path := range []string{"/api/v1/servers", "/api/v1/activity", "/api/v1/images/", "/api/v1/plays"} {
		if !strings.Contains(body, path) {
			t.Errorf("no %s in %s", path, body)
		}
	}
}
