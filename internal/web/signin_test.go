package web_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/web"
)

const (
	setupPath    = "/api/v1/setup"
	signOutPath  = "/api/v1/auth/sign-out"
	passwordPath = "/api/v1/auth/password" //nolint:gosec // G101: a route, not a credential
)

func expect(t *testing.T, what string, w *httptest.ResponseRecorder, status int, contains string) {
	t.Helper()
	if w.Code != status || !strings.Contains(w.Body.String(), contains) {
		t.Errorf("%s = %d %s, want %d with %q", what, w.Code, w.Body, status, contains)
	}
}

func setupBody(token, username, password string) string {
	return body(map[string]string{"setupToken": token, "username": username, "password": password})
}

func (w *world) setUp(body string) *httptest.ResponseRecorder {
	return w.request(request{method: http.MethodPost, path: setupPath, body: body})
}

func TestSetup_OnlySetupServedUntilOwnerExists(t *testing.T) {
	w := emptyWorld(t, deps())
	allowed := map[string]bool{"GET /healthz": true, "GET /readyz": true, "GET " + setupPath: true, "POST " + setupPath: true}

	for _, route := range web.Routes(w.deps) {
		key := route.Method + " " + route.Path
		got := w.request(request{method: route.Method, path: route.Path})
		gated := got.Code == http.StatusConflict && strings.Contains(got.Body.String(), `"setup_required"`)
		if gated == allowed[key] {
			t.Errorf("%s = %d %s", key, got.Code, got.Body)
		}
	}
	expect(t, "status", w.request(request{path: setupPath}), http.StatusOK, `"required":true`)
}

func TestSetup_CreatesTheOwnerOnce(t *testing.T) {
	w := emptyWorld(t, deps())
	token, err := w.deps.Auth.NewSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	expect(t, "wrong token", w.setUp(setupBody("guess", "owner", password)), http.StatusForbidden, `"setup_token_invalid"`)
	expect(t, "bad name", w.setUp(setupBody(token, "a b", password)), http.StatusBadRequest, `"field":"username"`)
	expect(t, "short password", w.setUp(setupBody(token, "owner", "short")), http.StatusBadRequest, `"field":"password"`)
	expect(t, "cross-site", w.request(request{method: http.MethodPost, path: setupPath,
		body: setupBody(token, "owner", password), header: map[string]string{"Origin": "https://evil.example"}}),
		http.StatusForbidden, `"cross_origin"`)
	expect(t, "form post", w.request(request{method: http.MethodPost, path: setupPath, body: "username=owner",
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}}), http.StatusUnsupportedMediaType, "")
	expect(t, "create", w.setUp(setupBody(token, "owner", password)), http.StatusCreated, `"accountId"`)
	expect(t, "again", w.setUp(setupBody(token, "other", password)), http.StatusConflict, `"already_set_up"`)
	expect(t, "status", w.request(request{path: setupPath}), http.StatusOK, `"required":false`)
}

func TestSetup_ConcurrentRequestsCreateOneOwner(t *testing.T) {
	w := emptyWorld(t, deps())
	token, err := w.deps.Auth.NewSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	codes := make([]int, 50)
	var group sync.WaitGroup
	for i := range codes {
		// Each from its own address: the limit per address is not what this
		// tests, and the shared fake clock cannot keep it out of the way.
		group.Go(func() {
			codes[i] = w.request(request{method: http.MethodPost, path: setupPath, body: setupBody(token, "owner", password),
				peer: fmt.Sprintf("192.0.2.%d:1000", i+1)}).Code
		})
	}
	group.Wait()

	seen := map[int]int{}
	for _, code := range codes {
		seen[code]++
	}
	var accounts int
	err = w.owner.QueryRow(t.Context(), `select count(*) from account`).Scan(&accounts)
	if err != nil || accounts != 1 || seen[http.StatusCreated] != 1 ||
		seen[http.StatusCreated]+seen[http.StatusConflict]+seen[http.StatusForbidden] != 50 {
		t.Errorf("accounts %d, answers %v, %v", accounts, seen, err)
	}
}

func TestSetup_TokenNeverLogged(t *testing.T) {
	logged := &logs{}
	d := deps()
	d.Logger = slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	w := emptyWorld(t, d)
	token, err := w.deps.Auth.NewSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	w.setUp(setupBody(token, "a b", password))
	w.setUp(`{"setupToken":"` + token + `",`)
	w.setUp(setupBody(token+"x", "owner", password))
	w.setUp(setupBody(token, "owner", password))
	// A failure nobody planned for is logged with its error.
	if _, err := w.owner.Exec(t.Context(), `drop table session cascade`); err != nil {
		t.Fatal(err)
	}
	expect(t, "broken", w.signIn("owner", password), http.StatusInternalServerError, "")

	if out := logged.String(); out == "" || strings.Contains(out, token) || strings.Contains(out, password) {
		t.Errorf("log = %s", out)
	}
}

func TestSignIn_SetsTheSessionCookie(t *testing.T) {
	for secure, name := range map[bool]string{true: "__Host-tallyfin_session", false: "tallyfin_session"} {
		d := deps()
		d.SecureCookie = secure
		w := newWorld(t, d)

		got := w.signIn("Owner", password)

		cookies := got.Result().Cookies()
		if got.Code != http.StatusOK || len(cookies) != 1 {
			t.Fatalf("secure %v: %d %s, cookies %v", secure, got.Code, got.Body, cookies)
		}
		c := cookies[0]
		if c.Name != name || c.Secure != secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" ||
			c.Domain != "" || c.Expires.IsZero() || strings.Contains(got.Body.String(), c.Value) {
			t.Errorf("secure %v: cookie %+v, body %s", secure, c, got.Body)
		}
		var answer struct{ CSRFToken, Redirect string }
		if err := json.Unmarshal(got.Body.Bytes(), &answer); err != nil || answer.CSRFToken != w.deps.Auth.CSRFToken(c.Value) || answer.Redirect != "/" {
			t.Errorf("answer %+v, %v", answer, err)
		}
		expect(t, "me", w.request(request{path: "/api/v1/me", cookies: cookies}), http.StatusOK, `"csrfToken":"`+answer.CSRFToken+`"`)
	}
}

func TestSignIn_RedirectStaysOnThisServer(t *testing.T) {
	w := newWorld(t, deps())
	for target, want := range map[string]string{"/history": "/history", "https://evil.example": "/", "//evil.example": "/"} {
		got := w.request(request{method: http.MethodPost, path: "/api/v1/auth/sign-in",
			body: body(map[string]string{"username": "owner", "password": password, "redirect": target})})

		expect(t, target, got, http.StatusOK, `"redirect":"`+want+`"`)
	}
}

func TestSignIn_FailureLogsTheAddressUnlessSwitchedOff(t *testing.T) {
	for logAddress, want := range map[bool]bool{true: true, false: false} {
		logged := &logs{}
		d := deps()
		d.Logger = slog.New(slog.NewTextHandler(logged, nil))
		d.LogSignInAddress = logAddress
		w := newWorld(t, d)

		got := w.signIn("hunter2-typed-as-name", "not the password")

		expect(t, "sign in", got, http.StatusUnauthorized, `"invalid_credentials"`)
		out := logged.String()
		if !strings.Contains(out, "failed sign-in") || strings.Contains(out, "192.0.2.1") != want ||
			strings.Contains(out, "hunter2") || len(got.Result().Cookies()) != 0 {
			t.Errorf("address %v: log %s", logAddress, out)
		}
	}
}

func TestSession_BadCookieIsRefused(t *testing.T) {
	w := newWorld(t, deps())

	got := w.request(request{path: "/api/v1/me", cookies: []*http.Cookie{{Name: "tallyfin_session", Value: "stale"}}})

	expect(t, "stale", got, http.StatusUnauthorized, `"invalid_credential"`)
}

func TestSignOut_EndsTheSessionAndClearsTheCookie(t *testing.T) {
	w := newWorld(t, deps())
	cookies := w.signedIn("viewer")

	refused := w.request(request{method: http.MethodPost, path: signOutPath, cookies: cookies, noCSRF: true})
	got := w.request(request{method: http.MethodPost, path: signOutPath, cookies: cookies})

	expect(t, "without CSRF", refused, http.StatusForbidden, `"csrf_failed"`)
	cleared := got.Result().Cookies()
	if got.Code != http.StatusNoContent || len(cleared) != 1 || cleared[0].MaxAge >= 0 || cleared[0].Value != "" {
		t.Errorf("sign out = %d, cookies %v", got.Code, cleared)
	}
	expect(t, "after", w.request(request{path: "/api/v1/me", cookies: cookies}), http.StatusUnauthorized, "")
}

func (w *world) changePassword(cookies []*http.Cookie, current, replacement string) *httptest.ResponseRecorder {
	return w.request(request{method: http.MethodPost, path: passwordPath, cookies: cookies,
		body: body(map[string]string{"currentPassword": current, "newPassword": replacement})})
}

func TestPasswordChange_ReplacesEverySession(t *testing.T) {
	w := newWorld(t, deps())
	mine, other := w.signedIn("admin"), w.signedIn("admin")

	expect(t, "wrong", w.changePassword(mine, "not the password", "a whole new password"), http.StatusForbidden, `"wrong_password"`)
	expect(t, "short", w.changePassword(mine, password, "short"), http.StatusBadRequest, `"field":"newPassword"`)
	got := w.changePassword(mine, password, "a whole new password")

	expect(t, "change", got, http.StatusOK, `"csrfToken"`)
	for _, old := range [][]*http.Cookie{mine, other} {
		expect(t, "old session", w.request(request{path: "/api/v1/me", cookies: old}), http.StatusUnauthorized, "")
	}
	expect(t, "new session", w.request(request{path: "/api/v1/me", cookies: got.Result().Cookies()}), http.StatusOK, "")
}

func TestPasswordChange_IsRateLimited(t *testing.T) {
	w := newWorld(t, deps())
	w.clock.step = 0
	cookies := w.signedIn("admin")

	for range 5 {
		expect(t, "guess", w.changePassword(cookies, "not the password", "a whole new password"), http.StatusForbidden, "")
	}

	expect(t, "sixth", w.changePassword(cookies, password, "a whole new password"), http.StatusTooManyRequests, `"rate_limited"`)
}

func TestPasswordAndSignOut_AreForSessionsOnly(t *testing.T) {
	w := newWorld(t, deps())

	for _, path := range []string{signOutPath, passwordPath} {
		got := w.as("token "+string(authz.Scopes()[0]), http.MethodPost, path)

		expect(t, path, got, http.StatusForbidden, `"forbidden"`)
	}
}
