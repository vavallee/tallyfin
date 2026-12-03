// Package authz decides who may call which route.
package authz

import (
	"fmt"
	"slices"
	"strings"
)

// Role is an account's role.
type Role string

// The roles of docs/ARCHITECTURE.md 3.4. Admin may call every route; the
// others only the routes that list them.
const (
	Admin  Role = "admin"
	Viewer Role = "viewer"
	User   Role = "user"
)

// Method is how a caller proved who they are.
type Method string

// The ways a request is authenticated.
const (
	Session Method = "session"
	Token   Method = "token"
)

// Scope is what an API token may do.
type Scope string

// AnyToken is declared by a route that every valid token may call, whatever
// its scopes. It cannot be granted to a token.
const AnyToken Scope = "*"

// Data says whose rows a route returns or changes.
type Data string

// The data scopes a route declares.
const (
	NoData  Data = "none" // nothing that belongs to a Jellyfin user
	OwnData Data = "own"  // rows filtered to the caller's linked users, in SQL
	AllData Data = "all"  // every user's rows
)

// Principal is an authenticated caller. The zero Principal is anonymous.
type Principal struct {
	AccountID int64
	Role      Role // the account's current role, for a token too
	Owner     bool
	Method    Method
	Scopes    []Scope // of the token
	TokenID   int64   // of the token
}

// Route is one endpoint and who may call it.
type Route struct {
	Method, Path string
	Roles        []Role // roles besides Admin
	Scope        Scope  // what a token needs; empty refuses every token
	Data         Data
	Self         bool // changes only the caller's own account
	// Networks says the route may be opened to listed networks without a
	// credential; FromNetwork says this request comes from one.
	Networks, FromNetwork bool
}

// Decision is the answer for one principal and one route.
type Decision int

// The decisions. The zero Decision refuses.
const (
	Forbidden Decision = iota
	Unauthenticated
	Allow
)

var (
	scopes = []Scope{
		"activity:read", "history:read", "stats:read", "catalogue:read", "users:read",
		"history:write", "sessions:control", "notifications:read", "notifications:write",
		"newsletters:write", "exports:write", "imports:write", "settings:read",
		"settings:write", "servers:write", "audit:read", "metrics:read",
	}
	// public is the whole list of what answers without a credential (B12).
	public = []string{
		"GET /healthz", "GET /readyz",
		"GET /api/v1/setup", "POST /api/v1/setup", "POST /api/v1/auth/sign-in",
	}
)

// Anonymous reports whether the principal holds no credential. A principal
// without a role, or without a known method, counts as anonymous.
func (p Principal) Anonymous() bool { return p.Role == "" || p.Method != Session && p.Method != Token }

// Scopes returns the closed set of scopes a token can be granted.
func Scopes() []Scope { return slices.Clone(scopes) }

// Grantable returns the scopes an account of the role may give a token: all of
// them to an admin, the reading ones to a viewer, and to a user those over
// their own plays and the catalogue. What a token may do is still decided per
// request, from the account's role then.
func Grantable(role Role) []Scope {
	switch role {
	case Admin:
		return Scopes()
	case Viewer:
		return slices.DeleteFunc(Scopes(), func(s Scope) bool { return !strings.HasSuffix(string(s), ":read") })
	case User:
		return []Scope{"activity:read", "history:read", "stats:read", "catalogue:read"}
	}
	return nil
}

// Public reports whether the route is on the list that needs no credential.
func Public(method, path string) bool { return slices.Contains(public, method+" "+path) }

// Decide answers whether p may call the route. It is the only place an access
// question is answered (B33).
func Decide(p Principal, route Route) Decision {
	switch {
	case Public(route.Method, route.Path):
		return Allow
	case route.Networks && route.FromNetwork:
		return Allow
	case p.Anonymous():
		return Unauthenticated
	case !roleMay(p.Role, route):
		return Forbidden
	case p.Method == Token && !tokenMay(p.Scopes, route.Scope):
		return Forbidden
	}
	return Allow
}

func roleMay(role Role, route Route) bool {
	switch role {
	case Admin:
		return true
	case Viewer:
		return slices.Contains(route.Roles, role)
	case User:
		return slices.Contains(route.Roles, role) && route.Data != AllData
	}
	return false
}

func tokenMay(held []Scope, needed Scope) bool {
	switch needed {
	case "":
		return false
	case AnyToken:
		return true
	}
	return slices.Contains(held, needed)
}

// Validate reports what is wrong with the declaration of a route: anything
// that Decide could not enforce as written.
func Validate(route Route) error {
	if problem := declarationProblem(route); problem != "" {
		return fmt.Errorf("route %s %s: %s", route.Method, route.Path, problem)
	}
	return nil
}

func declarationProblem(route Route) string {
	switch {
	case route.Networks && (route.Method != "GET" || route.Data != NoData || Public(route.Method, route.Path)):
		return "may be opened to networks only if it reads nothing of any user"
	case Public(route.Method, route.Path):
		if len(route.Roles) > 0 || route.Scope != "" {
			return "is public, so it cannot declare roles or a scope"
		}
		return ""
	case !slices.Contains([]Data{NoData, OwnData, AllData}, route.Data):
		return "must declare its data scope"
	case route.Scope != "" && route.Scope != AnyToken && !slices.Contains(scopes, route.Scope):
		return "declares an unknown scope"
	case route.Self && route.Scope != "":
		return "changes the caller's own account, so no token may call it"
	}
	return rolesProblem(route)
}

func rolesProblem(route Route) string {
	for _, role := range route.Roles {
		switch {
		case role != Admin && role != Viewer && role != User:
			return "lists an unknown role"
		case role == Viewer && route.Method != "GET" && !route.Self:
			return "lets a viewer change something"
		case role == User && route.Data == AllData:
			return "lets a user reach every user's data"
		}
	}
	return ""
}
