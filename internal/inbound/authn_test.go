package inbound_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

// principals are the callers a test can be, chosen by the X-Test-As header.
var principals = map[string]authz.Principal{
	"admin":         {AccountID: 1, Role: authz.Admin, Method: authz.Session},
	"viewer":        {AccountID: 2, Role: authz.Viewer, Method: authz.Session},
	"user":          {AccountID: 3, Role: authz.User, Method: authz.Session},
	"read token":    {AccountID: 1, Role: authz.Admin, Method: authz.Token, Scopes: []authz.Scope{"history:read"}},
	"write token":   {AccountID: 1, Role: authz.Admin, Method: authz.Token, Scopes: []authz.Scope{"history:write"}},
	"demoted token": {AccountID: 1, Role: authz.User, Method: authz.Token, Scopes: []authz.Scope{"history:write"}},
}

func testAuthenticate(r *http.Request) (authz.Principal, error) {
	name := r.Header.Get("X-Test-As")
	switch name {
	case "":
		return authz.Principal{}, nil
	case "revoked token", "expired token":
		return authz.Principal{}, inbound.ErrBadCredential
	case "store down":
		return authz.Principal{}, errors.New("connection refused to 10.0.0.9")
	}
	return principals[name], nil
}

func as(name string) map[string]string { return map[string]string{"X-Test-As": name} }

func guarded() []inbound.Route {
	viewer, everyone := []authz.Role{authz.Viewer}, []authz.Role{authz.Viewer, authz.User}
	return []inbound.Route{
		{Method: http.MethodGet, Path: "/healthz", Handle: ok},
		{Method: http.MethodGet, Path: "/own", Handle: ok, Roles: everyone, Scope: "history:read", Data: authz.OwnData},
		{Method: http.MethodGet, Path: "/all", Handle: ok, Roles: viewer, Scope: "history:read", Data: authz.AllData},
		{Method: http.MethodDelete, Path: "/all/{id}", Handle: ok, Scope: "history:write", Data: authz.AllData},
		{Method: http.MethodPost, Path: "/tokens", Handle: ok, Data: authz.NoData},
	}
}

func TestRouter_AuthorisationMatrix(t *testing.T) {
	r := router(t, inbound.Config{Routes: guarded(), Authenticate: testAuthenticate})
	const yes, no, who = http.StatusOK, http.StatusForbidden, http.StatusUnauthorized
	columns := []string{"", "user", "viewer", "admin", "read token", "write token", "demoted token", "revoked token", "expired token"}

	for route, want := range map[[2]string][]int{
		{"GET", "/healthz"}:      {yes, yes, yes, yes, yes, yes, yes, yes, yes},
		{"GET", "/own"}:          {who, yes, yes, yes, yes, no, no, who, who},
		{"GET", "/all"}:          {who, no, yes, yes, yes, no, no, who, who},
		{"DELETE", "/all/7"}:     {who, no, no, yes, no, yes, no, who, who},
		{"DELETE", "/all/a%2Fb"}: {who, no, no, yes, no, yes, no, who, who},
		{"POST", "/tokens"}:      {who, no, no, yes, no, no, no, who, who},
	} {
		for i, name := range columns {
			w := serve(r, call{method: route[0], target: route[1], header: as(name)})

			if w.Code != want[i] {
				t.Errorf("%s %s as %q = %d, want %d", route[0], route[1], name, w.Code, want[i])
			}
		}
	}
}

func TestRouter_RefusalsAreProblemsAndRunNothing(t *testing.T) {
	ran, audited := false, 0
	r := router(t, inbound.Config{
		Authenticate: testAuthenticate,
		Audit:        func(context.Context, inbound.AuditEvent) { audited++ },
		Routes: []inbound.Route{{
			Method: http.MethodPost, Path: "/x", Data: authz.NoData, Audit: "x.changed",
			Handle: func(w http.ResponseWriter, req *http.Request) error { ran = true; return ok(w, req) },
		}},
	})

	anonymous := serve(r, call{method: http.MethodPost})
	expectProblem(t, anonymous, http.StatusUnauthorized, "authentication_required")
	expectProblem(t, serve(r, call{method: http.MethodPost, header: as("revoked token")}), http.StatusUnauthorized, "invalid_credential")
	expectProblem(t, serve(r, call{method: http.MethodPost, header: as("user")}), http.StatusForbidden, "forbidden")

	if got := anonymous.Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	if ran || audited != 0 {
		t.Errorf("handler ran = %v, audited = %d", ran, audited)
	}
}

func TestRouter_AuthenticationFailureIsNotAnonymity(t *testing.T) {
	r := router(t, inbound.Config{Routes: guarded(), Authenticate: testAuthenticate})

	w := serve(r, call{target: "/own", header: as("store down")})

	expectProblem(t, w, http.StatusInternalServerError, "internal_error")
}

func TestRouter_PublicRoutesDoNotAuthenticate(t *testing.T) {
	asked := false
	r := router(t, inbound.Config{Routes: guarded(), Authenticate: func(*http.Request) (authz.Principal, error) {
		asked = true
		return authz.Principal{}, errors.New("database down")
	}})

	w := serve(r, call{target: "/healthz"})

	if w.Code != http.StatusOK || asked {
		t.Errorf("healthz = %d, authenticated = %v", w.Code, asked)
	}
}

func TestRouter_WithoutAnAuthenticatorEveryoneIsAnonymous(t *testing.T) {
	r, err := inbound.New(inbound.Config{Routes: guarded(), AllowedHosts: []string{"stats.example"}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for target, want := range map[string]int{"/healthz": http.StatusOK, "/own": http.StatusUnauthorized} {
		if w := serve(r, call{target: target}); w.Code != want {
			t.Errorf("%s = %d, want %d", target, w.Code, want)
		}
	}
}

func TestRouter_HandlerAndAuditSeeThePrincipal(t *testing.T) {
	var handled, audited authz.Principal
	r := router(t, inbound.Config{
		Authenticate: testAuthenticate,
		Audit:        func(ctx context.Context, _ inbound.AuditEvent) { audited = inbound.PrincipalFrom(ctx) },
		Routes: []inbound.Route{{
			Method: http.MethodPost, Path: "/x", Data: authz.NoData, Audit: "x.changed",
			Handle: func(w http.ResponseWriter, req *http.Request) error {
				handled = inbound.PrincipalFrom(req.Context())
				return ok(w, req)
			},
		}},
	})

	serve(r, call{method: http.MethodPost, header: as("admin")})

	if handled.AccountID != 1 || audited.AccountID != 1 {
		t.Errorf("handler saw %+v, audit saw %+v", handled, audited)
	}
}

func TestRouter_RefusesAnUnenforceableDeclaration(t *testing.T) {
	_, err := inbound.New(inbound.Config{Routes: []inbound.Route{
		{Method: http.MethodPost, Path: "/x", Handle: ok, Roles: []authz.Role{authz.Viewer}, Data: authz.NoData},
	}})

	if err == nil {
		t.Error("a route letting a viewer change things was accepted")
	}
}

func TestRoutes_NewRouteClosedToUserAndViewerByDefault(t *testing.T) {
	// The least a route can declare.
	r := router(t, inbound.Config{Authenticate: testAuthenticate, Routes: []inbound.Route{
		{Method: http.MethodGet, Path: "/new", Handle: ok, Data: authz.NoData},
	}})

	for name, want := range map[string]int{"user": 403, "viewer": 403, "read token": 403, "": 401, "admin": 200} {
		if w := serve(r, call{target: "/new", header: as(name)}); w.Code != want {
			t.Errorf("as %q = %d, want %d", name, w.Code, want)
		}
	}
}

func TestRouter_RegisteredListsWhatIsServed(t *testing.T) {
	r := router(t, inbound.Config{Routes: guarded()})

	want := []string{"DELETE /all/{id}", "GET /all", "GET /healthz", "GET /own", "POST /tokens"}
	if got := r.Registered(); !slices.Equal(got, want) {
		t.Errorf("Registered() = %v, want %v", got, want)
	}
}

func TestAudit_HandlerNamesTheSubject(t *testing.T) {
	var got inbound.Subject
	r := router(t, inbound.Config{
		Audit: func(_ context.Context, e inbound.AuditEvent) { got = e.Subject },
		Routes: []inbound.Route{{Method: http.MethodPost, Path: "/api/v1/auth/sign-in", Audit: "auth.sign_in",
			Handle: func(w http.ResponseWriter, req *http.Request) error {
				inbound.Annotate(req.Context(), inbound.Subject{AccountID: 4, Method: "password"})
				inbound.Annotate(req.Context(), inbound.Subject{Target: "thing"})
				return ok(w, req)
			}}},
	})

	serve(r, call{method: http.MethodPost, target: "/api/v1/auth/sign-in"})

	if got != (inbound.Subject{AccountID: 4, Method: "password", Target: "thing"}) {
		t.Errorf("subject = %+v", got)
	}
}
