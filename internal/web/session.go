package web

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

// CSRFHeader carries the CSRF token of a session.
const CSRFHeader = "X-CSRF-Token"

const cookieName = "tallyfin_session"

// sessionCookieName has the __Host- prefix when the cookie is Secure: browsers
// then accept it only from this host, over TLS, for every path. A browser
// refuses the prefix on a plain-http cookie.
func (d Deps) sessionCookieName() string {
	if d.SecureCookie {
		return "__Host-" + cookieName
	}
	return cookieName
}

func (d Deps) sessionToken(r *http.Request) string {
	cookie, err := r.Cookie(d.sessionCookieName())
	if err != nil {
		return ""
	}
	return cookie.Value
}

// tokenText matches the start of an API token, up to its secret.
var tokenText = regexp.MustCompile(auth.TokenPrefix + `[A-Za-z0-9]{16}_`)

// tokenInQuery reports whether the URL carries an API token. A credential in a
// URL reaches access logs and browser histories (C11).
func tokenInQuery(u *url.URL) bool {
	query, err := url.QueryUnescape(u.RawQuery)
	if err != nil {
		query = u.RawQuery
	}
	return tokenText.MatchString(query)
}

// bearerToken returns the API token of the Authorization header. Other
// schemes and other issuers' bearer tokens, such as a reverse proxy's own
// sign-in, are not ours to judge.
func bearerToken(r *http.Request) (string, bool) {
	scheme, value, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	value = strings.TrimSpace(value)
	return value, strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(value, auth.TokenPrefix)
}

// Authenticate reads the API token or the session cookie. It is
// inbound.Config.Authenticate.
func (d Deps) Authenticate(r *http.Request) (authz.Principal, error) {
	if tokenInQuery(r.URL) {
		return authz.Principal{}, inbound.ErrBadCredential
	}
	if text, sent := bearerToken(r); sent {
		principal, err := d.Auth.AuthenticateToken(r.Context(), text, inbound.ClientFrom(r.Context()).Addr)
		if errors.Is(err, auth.ErrNoToken) {
			return authz.Principal{}, inbound.ErrBadCredential
		}
		return principal, err
	}
	token := d.sessionToken(r)
	if token == "" {
		return authz.Principal{}, nil
	}
	principal, err := d.Auth.Authenticate(r.Context(), token)
	if errors.Is(err, auth.ErrNoSession) {
		return authz.Principal{}, inbound.ErrBadCredential
	}
	return principal, err
}

// VerifyCSRF is inbound.Config.VerifyCSRF.
func (d Deps) VerifyCSRF(r *http.Request) bool {
	return d.Auth.CSRFMatches(d.sessionToken(r), r.Header.Get(CSRFHeader))
}

// setCookie sends the session cookie, or with the zero Signed removes it.
// Secure is off only for a plain-http deployment, which is warned about at
// startup (THREAT_MODEL.md C7).
func (d Deps) setCookie(w http.ResponseWriter, signed auth.Signed) {
	cookie := &http.Cookie{
		Name: d.sessionCookieName(), Value: signed.Token, Path: "/", Expires: signed.Expires,
		HttpOnly: true, Secure: d.SecureCookie, SameSite: http.SameSiteLaxMode,
	}
	if signed.Token == "" {
		cookie.Expires, cookie.MaxAge = time.Time{}, -1
	}
	http.SetCookie(w, cookie)
}
