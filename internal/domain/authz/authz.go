// Package authz decides who may call which route.
package authz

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
}

// Route is one endpoint and who may call it.
type Route struct {
	Method, Path string
	Roles        []Role // roles besides Admin
	Scope        Scope  // what a token needs; empty refuses every token
	Data         Data
}

// Decision is the answer for one principal and one route.
type Decision int

// The decisions. The zero Decision refuses.
const (
	Forbidden Decision = iota
	Unauthenticated
	Allow
)

// Anonymous reports whether the principal holds no credential.
func (p Principal) Anonymous() bool { return false }

// Scopes returns the closed set of scopes a token can be granted.
func Scopes() []Scope { return nil }

// Public reports whether the route is on the list that needs no credential.
func Public(method, path string) bool { return false }

// Decide answers whether p may call the route.
func Decide(p Principal, route Route) Decision { return Forbidden }

// Validate reports what is wrong with the declaration of a route.
func Validate(route Route) error { return nil }
