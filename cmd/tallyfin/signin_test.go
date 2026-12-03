package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/outbound"
)

const ownerPassword = "correct horse battery"

var setupTokenLine = regexp.MustCompile(`(?m)^setup token: (\S+)$`)

// client is a browser-like caller of a running server.
type client struct {
	t      *testing.T
	base   string
	cookie string
	csrf   string
}

func (c *client) call(method, path string, body map[string]string) (int, string) {
	c.t.Helper()
	transport, err := outbound.NewClient(outbound.Config{Policy: netpolicy.OperatorService, Timeout: 10 * time.Second, BodyCap: 1 << 16})
	if err != nil {
		c.t.Fatal(err)
	}
	var encoded []byte
	if body != nil {
		encoded, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.base+path, bytes.NewReader(encoded))
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := transport.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	if set := resp.Header.Get("Set-Cookie"); set != "" {
		c.cookie, _, _ = strings.Cut(set, ";")
		var answer struct{ CSRFToken string }
		_ = json.Unmarshal(resp.Body, &answer)
		c.csrf = answer.CSRFToken
	}
	return resp.Status, string(resp.Body)
}

func setupToken(t *testing.T, console string) string {
	t.Helper()
	found := setupTokenLine.FindAllStringSubmatch(console, -1)
	if len(found) != 1 {
		t.Fatalf("setup token printed %d times:\n%s", len(found), console)
	}
	return found[0][1]
}

func TestServe_SetupSignInAndSignOut(t *testing.T) {
	databaseURL := schemaURL(t)
	vars := serveEnv(t, databaseURL)
	s := startServe(t, vars)
	c := &client{t: t, base: "http://" + s.addr}
	token := setupToken(t, s.console.String())
	account := map[string]string{"username": "owner", "password": ownerPassword}

	created, createdBody := c.call(http.MethodPost, "/api/v1/setup",
		map[string]string{"setupToken": token, "username": "owner", "password": ownerPassword})
	signedIn, signedBody := c.call(http.MethodPost, "/api/v1/auth/sign-in", account)
	me, meBody := c.call(http.MethodGet, "/api/v1/me", nil)
	if status, audited := c.call(http.MethodGet, "/api/v1/audit", nil); status != http.StatusOK ||
		!strings.Contains(audited, `"auth.sign_in"`) {
		t.Errorf("audit = %d %s", status, audited)
	}
	cookie := c.cookie
	out, outBody := c.call(http.MethodPost, "/api/v1/auth/sign-out", nil)
	c.cookie = cookie
	after, _ := c.call(http.MethodGet, "/api/v1/me", nil)
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}

	if created != http.StatusCreated || signedIn != http.StatusOK || me != http.StatusOK ||
		out != http.StatusNoContent || after != http.StatusUnauthorized {
		t.Errorf("setup %d %s\nsign in %d %s\nme %d %s\nsign out %d %s\nafter %d",
			created, createdBody, signedIn, signedBody, me, meBody, out, outBody, after)
	}
	log := s.log.String()
	for name, secret := range map[string]string{"setup token": token, "password": ownerPassword, "cookie": strings.SplitN(cookie, "=", 2)[1]} {
		if secret == "" || strings.Contains(log, secret) {
			t.Errorf("the %s is in the log:\n%s", name, log)
		}
	}
	if !strings.Contains(log, "sign-in cookies are not Secure") { // the public URL is plain http
		t.Errorf("no cookie warning:\n%s", log)
	}

	resetThenSignIn(t, databaseURL, vars)
}

// With an owner, a restart prints no token and reset-password works.
func resetThenSignIn(t *testing.T, databaseURL string, vars map[string]string) {
	t.Helper()
	s := startServe(t, serveEnv(t, databaseURL))
	var reset bytes.Buffer
	resetErr := run(context.Background(), []string{"reset-password", "Owner"}, env(vars),
		streams{in: strings.NewReader("a whole new password\n"), out: &reset})
	b := &client{t: t, base: "http://" + s.addr}
	old, _ := b.call(http.MethodPost, "/api/v1/auth/sign-in", map[string]string{"username": "owner", "password": ownerPassword})
	fresh, _ := b.call(http.MethodPost, "/api/v1/auth/sign-in", map[string]string{"username": "owner", "password": "a whole new password"})
	status, audited := b.call(http.MethodGet, "/api/v1/audit", nil)
	if status != http.StatusOK || !strings.Contains(audited, `"account.password_reset"`) {
		t.Errorf("audit = %d %s", status, audited)
	}
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}

	if setupTokenLine.MatchString(s.console.String()) {
		t.Error("a setup token was printed although the owner exists")
	}
	if resetErr != nil || reset.String() != "password reset; 0 sessions ended, 0 tokens revoked\n" || old != http.StatusUnauthorized || fresh != http.StatusOK {
		t.Errorf("reset %q %v, old password %d, new %d", reset.String(), resetErr, old, fresh)
	}
}

// The Host allowlist guards setup, which asks no credential, and is lifted
// once every request needs one.
func TestServe_HostAllowlistAppliesUntilTheOwnerExists(t *testing.T) {
	vars := serveEnv(t, schemaURL(t))
	vars["TALLYFIN_PUBLIC_URL"] = "https://stats.example"
	s := startServe(t, vars)
	c := &client{t: t, base: "http://" + s.addr}
	token := setupToken(t, s.console.String())
	rebound := func() int {
		status, _ := c.callAs("rebound.example", "/api/v1/setup")
		return status
	}

	before := rebound()
	c.call(http.MethodPost, "/api/v1/setup", map[string]string{"setupToken": token, "username": "owner", "password": ownerPassword})
	after := rebound()
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}

	if before != http.StatusMisdirectedRequest || after != http.StatusOK {
		t.Errorf("before %d, after %d", before, after)
	}
	if strings.Contains(s.log.String(), "sign-in cookies are not Secure") {
		t.Error("warned although the public URL is https")
	}
}

func (c *client) callAs(host, path string) (int, string) {
	c.t.Helper()
	transport, err := outbound.NewClient(outbound.Config{Policy: netpolicy.OperatorService, Timeout: 10 * time.Second, BodyCap: 1 << 16})
	if err != nil {
		c.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(c.t.Context(), http.MethodGet, c.base+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Host = host
	resp, err := transport.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp.Status, string(resp.Body)
}

func TestResetPassword_Refusals(t *testing.T) {
	databaseURL := schemaURL(t)
	if _, err := command(t, databaseURL, "migrate"); err != nil {
		t.Fatal(err)
	}
	vars := env(map[string]string{"TALLYFIN_DATABASE_URL": databaseURL})
	for name, c := range map[string]struct {
		args  []string
		stdin string
		want  string
	}{
		"no username":    {[]string{"reset-password"}, "", "usage"},
		"extra argument": {[]string{"reset-password", "a", "b"}, "", "usage"},
		"no password":    {[]string{"reset-password", "owner"}, "", "standard input"},
		"no account":     {[]string{"reset-password", "owner"}, "a whole new password\n", "no such account"},
	} {
		err := run(context.Background(), c.args, vars, streams{in: strings.NewReader(c.stdin), out: &bytes.Buffer{}})

		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestServe_TokensCanBeDisabled(t *testing.T) {
	vars := serveEnv(t, schemaURL(t))
	vars["TALLYFIN_API_TOKENS_ENABLED"] = "false"
	s := startServe(t, vars)
	c := &client{t: t, base: "http://" + s.addr}
	account := map[string]string{"username": "owner", "password": ownerPassword}
	c.call(http.MethodPost, "/api/v1/setup",
		map[string]string{"setupToken": setupToken(t, s.console.String()), "username": "owner", "password": ownerPassword})
	c.call(http.MethodPost, "/api/v1/auth/sign-in", account)

	status, body := c.call(http.MethodPost, "/api/v1/tokens", map[string]string{"name": "x"})
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}

	if status != http.StatusForbidden || !strings.Contains(body, "tokens_disabled") {
		t.Errorf("create = %d %s", status, body)
	}
}
