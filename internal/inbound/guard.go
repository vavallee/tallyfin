package inbound

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// setup serves only the routes first-run setup needs until the owner account
// exists (C12).
func (rt *Router) setup(route Route, next http.Handler) http.Handler {
	if route.DuringSetup || rt.cfg.SetupComplete == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		complete, err := rt.cfg.SetupComplete(r.Context())
		switch {
		case err != nil:
			rt.fail(w, r, err)
		case !complete:
			rt.fail(w, r, &Problem{Status: http.StatusConflict, Code: "setup_required", Detail: "Create the owner account first."})
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// csrf stops another site making a browser change something (C13). A token is
// sent only by code that holds it, so a token request is exempt; the exemption
// follows what was verified, not what the request claims.
func (rt *Router) csrf(route Route, next http.Handler) http.Handler {
	if route.Method == http.MethodGet || route.Method == http.MethodHead || route.Method == http.MethodOptions {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := PrincipalFrom(r.Context()).Method
		switch {
		case method == authz.Token:
		case !rt.sameOrigin(r):
			rt.fail(w, r, &Problem{Status: http.StatusForbidden, Code: "cross_origin", Detail: "Requests from another site are not accepted."})
			return
		case method == authz.Session && (rt.cfg.VerifyCSRF == nil || !rt.cfg.VerifyCSRF(r)):
			rt.fail(w, r, &Problem{Status: http.StatusForbidden, Code: "csrf_failed", Detail: "The X-CSRF-Token header is missing or wrong."})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin trusts the browser's own statement where it makes one, which holds
// behind a proxy that rewrites Host, and compares Origin where it does not. A
// request with neither does not come from a web page.
func (rt *Router) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	origin := r.Header.Get("Origin")
	if origin == "" || strings.EqualFold(origin, rt.cfg.PublicOrigin) {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	// X-Forwarded-Host is only still here if a trusted proxy sent it.
	return strings.EqualFold(u.Host, r.Host) || strings.EqualFold(u.Host, lastValue(r.Header, "X-Forwarded-Host"))
}
