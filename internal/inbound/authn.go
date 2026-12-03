package inbound

import (
	"context"
	"errors"
	"net/http"

	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// ErrBadCredential is returned by Config.Authenticate for a credential that is
// unknown, revoked or expired.
var ErrBadCredential = errors.New("the credential is not valid")

// PrincipalFrom returns who sent the request ctx belongs to. It is the zero,
// anonymous Principal on public routes.
func PrincipalFrom(ctx context.Context) authz.Principal {
	p, _ := ctx.Value(principalKey).(authz.Principal)
	return p
}

// authenticate asks who sent the request. A public route does not ask, so a
// health probe answers while the account store is down.
func (rt *Router) authenticate(route Route, next http.Handler) http.Handler {
	if authz.Public(route.Method, route.Path) || rt.cfg.Authenticate == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, err := rt.cfg.Authenticate(r)
		switch {
		case errors.Is(err, ErrBadCredential):
			rt.challenge(w, r, "invalid_credential", "The credential is not valid.")
			return
		case err != nil:
			rt.fail(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, principal)))
	})
}

// authorize enforces the route's own declaration.
func (rt *Router) authorize(route Route, next http.Handler) http.Handler {
	access := route.Access()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked := access
		asked.FromNetwork = asked.Networks && rt.fromNetwork(route, r)
		switch authz.Decide(PrincipalFrom(r.Context()), asked) {
		case authz.Allow:
			next.ServeHTTP(w, r)
		case authz.Unauthenticated:
			rt.challenge(w, r, "authentication_required", "Sign in, or send a token.")
		default:
			rt.fail(w, r, &Problem{Status: http.StatusForbidden, Code: "forbidden", Detail: "This account or token may not do that."})
		}
	})
}

func (rt *Router) challenge(w http.ResponseWriter, r *http.Request, code, detail string) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	rt.fail(w, r, &Problem{Status: http.StatusUnauthorized, Code: code, Detail: detail})
}
