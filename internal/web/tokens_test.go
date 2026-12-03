package web_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/domain/authz"
)

const (
	tokensPath = "/api/v1/tokens" //nolint:gosec // G101: a route, not a credential
	mePath     = "/api/v1/me"
)

type tokenAnswer struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	PublicID  string   `json:"publicId"`
	Scopes    []string `json:"scopes"`
	CreatedAt string   `json:"createdAt"`
	ExpiresAt string   `json:"expiresAt"`
	Token     string   `json:"token"`
}

func decodeToken(t *testing.T, w *httptest.ResponseRecorder) tokenAnswer {
	t.Helper()
	var out tokenAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s: %v", w.Code, w.Body, err)
	}
	return out
}

func tokenID(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	return strconv.FormatInt(decodeToken(t, w).ID, 10)
}

func (w *world) createToken(cookies []*http.Cookie, spec string) *httptest.ResponseRecorder {
	return w.request(request{method: http.MethodPost, path: tokensPath, cookies: cookies, body: spec})
}

func TestTokens_CreateListUseAndRevoke(t *testing.T) {
	logged := &logs{}
	d := deps()
	d.Logger = slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	w := newWorld(t, d)
	cookies := w.signedIn("viewer")

	created := w.createToken(cookies, `{"name":"grafana","scopes":["stats:read"]}`)
	token := decodeToken(t, created)
	used := w.request(request{path: mePath, header: bearer(token.Token)})
	listed := w.request(request{path: tokensPath, cookies: cookies})
	others := w.request(request{path: tokensPath, cookies: w.signedIn("admin")})
	notTheirs := w.request(request{method: http.MethodDelete, path: tokensPath + "/" + tokenID(t, created), cookies: w.signedIn("admin")})
	revoked := w.request(request{method: http.MethodDelete, path: tokensPath + "/" + tokenID(t, created), cookies: cookies})

	if created.Code != http.StatusCreated || !strings.HasPrefix(token.Token, "tfy_"+token.PublicID+"_") ||
		token.Name != "grafana" || token.CreatedAt == "" || token.ExpiresAt == "" {
		t.Errorf("created %d %s", created.Code, created.Body)
	}
	expect(t, "use", used, http.StatusOK, `"method":"token"`)
	expect(t, "list", listed, http.StatusOK, `"name":"grafana"`)
	expect(t, "list shows last use", listed, http.StatusOK, `"lastUsedAt"`)
	if secret := token.Token[len("tfy_"+token.PublicID+"_"):]; strings.Contains(listed.Body.String(), secret) ||
		strings.Contains(logged.String(), secret) {
		t.Error("the secret is listed or logged")
	}
	expect(t, "another account's list", others, http.StatusOK, `"items":[]`)
	expect(t, "another account revoking", notTheirs, http.StatusNotFound, `"not_found"`)
	if revoked.Code != http.StatusNoContent {
		t.Errorf("revoke = %d %s", revoked.Code, revoked.Body)
	}
	expect(t, "after revocation", w.request(request{path: mePath, header: bearer(token.Token)}),
		http.StatusUnauthorized, `"invalid_credential"`)
}

func TestTokens_Refusals(t *testing.T) {
	w := newWorld(t, deps())
	cookies := w.signedIn("viewer")
	expect(t, "first", w.createToken(cookies, `{"name":"a","scopes":["stats:read"]}`), http.StatusCreated, "")

	for what, c := range map[string]struct {
		spec     string
		status   int
		contains string
	}{
		"taken":         {`{"name":"a","scopes":["stats:read"]}`, http.StatusConflict, `"token_name_taken"`},
		"no name":       {`{"scopes":["stats:read"]}`, http.StatusBadRequest, `"field":"name"`},
		"beyond role":   {`{"name":"b","scopes":["settings:write"]}`, http.StatusBadRequest, `"field":"scopes"`},
		"expiry":        {`{"name":"b","scopes":["stats:read"],"expiresInDays":5,"neverExpires":true}`, http.StatusBadRequest, `"field":"expiresInDays"`},
		"unknown field": {`{"name":"b","scopes":["stats:read"],"accountId":1}`, http.StatusBadRequest, `"invalid_body"`},
	} {
		expect(t, what, w.createToken(cookies, c.spec), c.status, c.contains)
	}
	forever := w.createToken(cookies, `{"name":"forever","scopes":["stats:read"],"neverExpires":true}`)
	if forever.Code != http.StatusCreated || strings.Contains(forever.Body.String(), "expiresAt") {
		t.Errorf("forever = %d %s", forever.Code, forever.Body)
	}
	expect(t, "no CSRF", w.request(request{method: http.MethodPost, path: tokensPath, cookies: cookies, noCSRF: true,
		body: `{"name":"c","scopes":["stats:read"]}`}), http.StatusForbidden, `"csrf_failed"`)
}

func TestToken_CannotMintToken(t *testing.T) {
	w := newWorld(t, deps())
	text, token := w.mint(w.ids["admin"], "all", authz.Scopes()...)

	for _, c := range []request{
		{method: http.MethodPost, path: tokensPath, body: `{"name":"child","scopes":["stats:read"]}`},
		{method: http.MethodGet, path: tokensPath},
		{method: http.MethodDelete, path: tokensPath + "/" + strconv.FormatInt(token.ID, 10)},
		{method: http.MethodPost, path: passwordPath, body: `{"currentPassword":"a","newPassword":"b"}`},
	} {
		c.header = bearer(text)
		expect(t, c.method+" "+c.path, w.request(c), http.StatusForbidden, `"forbidden"`)
	}
}

func TestToken_NeedsNoCSRFHeader(t *testing.T) {
	w := newWorld(t, deps())
	text, _ := w.mint(w.ids["admin"], "all", authz.Scopes()...)

	got := w.request(request{path: mePath, header: map[string]string{"Authorization": "bearer " + text, "Origin": "https://other.example"}})

	expect(t, "lower-case scheme", got, http.StatusOK, `"method":"token"`)
	if strings.Contains(got.Body.String(), "csrfToken") {
		t.Errorf("a token was given a CSRF token: %s", got.Body)
	}
}

// C11: a credential in a URL ends up in logs and histories. It is not read, and
// the request is refused even if it also carries a good credential.
func TestToken_InQueryStringRefused(t *testing.T) {
	w := newWorld(t, deps())
	text, _ := w.mint(w.ids["admin"], "all", authz.Scopes()...)
	encoded := strings.ReplaceAll(url.QueryEscape(text), "_", "%5F")

	for _, query := range []string{"token=" + text, "apikey=" + text, "access_token=" + encoded, text + "=1", "x=Bearer+" + text} {
		for what, c := range map[string]request{
			"alone":         {path: mePath + "?" + query},
			"with a header": {path: mePath + "?" + query, header: bearer(text)},
			"with a cookie": {path: mePath + "?" + query, cookies: w.signedIn("admin")},
		} {
			expect(t, what+" "+query, w.request(c), http.StatusUnauthorized, `"invalid_credential"`)
		}
	}
	expect(t, "an ordinary search for the prefix", w.request(request{path: mePath + "?q=tfy_", header: bearer(text)}), http.StatusOK, "")
}

// Authorization headers that are not a Tallyfin token belong to someone else,
// such as a reverse proxy's own sign-in, and do not displace the session.
func TestToken_OtherAuthorizationHeadersAreIgnored(t *testing.T) {
	w := newWorld(t, deps())
	cookies := w.signedIn("admin")

	for _, header := range []string{"Basic dXNlcjpwYXNz", "Bearer eyJhbGciOi.proxy.jwt", "Token abc"} {
		with := w.request(request{path: mePath, cookies: cookies, header: map[string]string{"Authorization": header}})
		without := w.request(request{path: mePath, header: map[string]string{"Authorization": header}})

		expect(t, header+" with a session", with, http.StatusOK, `"method":"session"`)
		expect(t, header+" alone", without, http.StatusUnauthorized, `"authentication_required"`)
	}
}

func TestToken_GlobalDisableRefusesAll(t *testing.T) {
	w := newWorld(t, deps(), func(c *auth.Config) { c.TokensDisabled = true })
	session := w.signedIn("admin")

	expect(t, "use", w.request(request{path: mePath, header: bearer("tfy_aaaaaaaaaaaaaaaa_b")}), http.StatusUnauthorized, `"invalid_credential"`)
	expect(t, "create", w.createToken(session, `{"name":"a","scopes":["stats:read"]}`), http.StatusForbidden, `"tokens_disabled"`)
	expect(t, "list", w.request(request{path: tokensPath, cookies: session}), http.StatusOK, `"items"`)
}
