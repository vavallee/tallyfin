package authz_test

import (
	"slices"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/authz"
)

func session(role authz.Role) authz.Principal {
	return authz.Principal{AccountID: 1, Role: role, Method: authz.Session}
}

func token(role authz.Role, scopes ...authz.Scope) authz.Principal {
	return authz.Principal{AccountID: 1, Role: role, Method: authz.Token, Scopes: scopes}
}

func TestDecide(t *testing.T) {
	route := func(scope authz.Scope, data authz.Data, roles ...authz.Role) authz.Route {
		return authz.Route{Method: "GET", Path: "/x", Roles: roles, Scope: scope, Data: data}
	}
	public := authz.Route{Method: "GET", Path: "/healthz"}
	adminOnly := route("settings:write", authz.AllData)
	readAll := route("history:read", authz.AllData, authz.Viewer)
	ownRows := route("history:read", authz.OwnData, authz.Viewer, authz.User)
	anyToken := route(authz.AnyToken, authz.NoData, authz.Viewer, authz.User)
	noToken := route("", authz.NoData)
	// A declaration Validate refuses must still not open the route.
	leaky := route("", authz.AllData, authz.User)

	for name, c := range map[string]struct {
		who   authz.Principal
		route authz.Route
		want  authz.Decision
	}{
		"anonymous, public":                {authz.Principal{}, public, authz.Allow},
		"anonymous, protected":             {authz.Principal{}, anyToken, authz.Unauthenticated},
		"no role is anonymous":             {authz.Principal{AccountID: 1, Method: authz.Session}, anyToken, authz.Unauthenticated},
		"no method is anonymous":           {authz.Principal{AccountID: 1, Role: authz.Admin}, anyToken, authz.Unauthenticated},
		"unknown method is anonymous":      {authz.Principal{AccountID: 1, Role: authz.Admin, Method: "basic"}, noToken, authz.Unauthenticated},
		"admin session":                    {session(authz.Admin), adminOnly, authz.Allow},
		"viewer, admin route":              {session(authz.Viewer), adminOnly, authz.Forbidden},
		"user, admin route":                {session(authz.User), adminOnly, authz.Forbidden},
		"viewer, listed":                   {session(authz.Viewer), readAll, authz.Allow},
		"user, not listed":                 {session(authz.User), readAll, authz.Forbidden},
		"user, own rows":                   {session(authz.User), ownRows, authz.Allow},
		"user, everyone's rows":            {session(authz.User), leaky, authz.Forbidden},
		"unknown role":                     {session("operator"), anyToken, authz.Forbidden},
		"token with the scope":             {token(authz.Admin, "settings:write"), adminOnly, authz.Allow},
		"token with another scope":         {token(authz.Admin, "settings:read"), adminOnly, authz.Forbidden},
		"token without scopes":             {token(authz.Admin), adminOnly, authz.Forbidden},
		"demoted owner's token":            {token(authz.User, "settings:write"), adminOnly, authz.Forbidden},
		"any token":                        {token(authz.User), anyToken, authz.Allow},
		"route open to no token":           {token(authz.Admin, "settings:write"), noToken, authz.Forbidden},
		"a token cannot be granted a star": {token(authz.Admin, authz.AnyToken), noToken, authz.Forbidden},
	} {
		if got := authz.Decide(c.who, c.route); got != c.want {
			t.Errorf("%s: Decide = %v, want %v", name, got, c.want)
		}
	}
}

func TestScopes_IsTheClosedSet(t *testing.T) {
	want := []authz.Scope{
		"activity:read", "history:read", "stats:read", "catalogue:read", "users:read",
		"history:write", "sessions:control", "notifications:read", "notifications:write",
		"newsletters:write", "exports:write", "imports:write", "settings:read",
		"settings:write", "servers:write", "audit:read", "metrics:read",
	}

	if got := authz.Scopes(); !slices.Equal(got, want) {
		t.Errorf("Scopes() = %v, want %v", got, want)
	}
}

func TestPublic_IsTheExplicitList(t *testing.T) {
	for route, want := range map[[2]string]bool{
		{"GET", "/healthz"}:               true,
		{"GET", "/readyz"}:                true,
		{"GET", "/api/v1/setup"}:          true,
		{"POST", "/api/v1/setup"}:         true,
		{"POST", "/api/v1/auth/sign-in"}:  true,
		{"POST", "/api/v1/auth/sign-out"}: false,
		{"POST", "/api/v1/auth/password"}: false,
		{"POST", "/healthz"}:              false,
		{"GET", "/api/v1/system/info"}:    false,
		{"GET", "/api/v1/me"}:             false,
		{"GET", "/api/v1/openapi.json"}:   false,
	} {
		if got := authz.Public(route[0], route[1]); got != want {
			t.Errorf("Public(%v) = %v", route, got)
		}
	}
}

func TestValidate_AcceptsWellFormedDeclarations(t *testing.T) {
	for name, route := range map[string]authz.Route{
		"public":      {Method: "GET", Path: "/healthz"},
		"admin only":  {Method: "DELETE", Path: "/x", Scope: "history:write", Data: authz.AllData},
		"no token":    {Method: "POST", Path: "/x", Data: authz.NoData},
		"viewer read": {Method: "GET", Path: "/x", Roles: []authz.Role{authz.Viewer}, Data: authz.AllData},
		"user read":   {Method: "GET", Path: "/x", Roles: []authz.Role{authz.User}, Data: authz.OwnData, Scope: authz.AnyToken},
		"own account": {Method: "POST", Path: "/x", Roles: []authz.Role{authz.Viewer}, Data: authz.NoData, Self: true},
	} {
		if err := authz.Validate(route); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValidate_RefusesDeclarationsThatCannotBeEnforced(t *testing.T) {
	data := authz.NoData
	for name, route := range map[string]authz.Route{
		"public with a role":    {Method: "GET", Path: "/healthz", Roles: []authz.Role{authz.User}},
		"public with a scope":   {Method: "GET", Path: "/healthz", Scope: authz.AnyToken},
		"no data scope":         {Method: "GET", Path: "/x"},
		"unknown data scope":    {Method: "GET", Path: "/x", Data: "some"},
		"unknown scope":         {Method: "GET", Path: "/x", Data: data, Scope: "history:reed"},
		"unknown role":          {Method: "GET", Path: "/x", Data: data, Roles: []authz.Role{"operator"}},
		"user reads everything": {Method: "GET", Path: "/x", Data: authz.AllData, Roles: []authz.Role{authz.User}},
		"viewer changes things": {Method: "POST", Path: "/x", Data: data, Roles: []authz.Role{authz.Viewer}},
		// A token must never change the credentials of the account behind it.
		"token changes own account": {Method: "POST", Path: "/x", Data: data, Self: true, Scope: authz.AnyToken},
	} {
		if err := authz.Validate(route); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// A token cannot be given a scope its account's role could never use, so that
// promoting the account later does not silently widen an old token.
func TestGrantable(t *testing.T) {
	want := map[authz.Role][]authz.Scope{
		authz.Admin: authz.Scopes(),
		authz.Viewer: {
			"activity:read", "history:read", "stats:read", "catalogue:read", "users:read",
			"notifications:read", "settings:read", "audit:read", "metrics:read",
		},
		authz.User: {"activity:read", "history:read", "stats:read", "catalogue:read"},
		"operator": nil,
	}
	for role, scopes := range want {
		if got := authz.Grantable(role); !slices.Equal(got, scopes) {
			t.Errorf("%s: %v, want %v", role, got, scopes)
		}
	}
}
