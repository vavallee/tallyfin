package web_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func (w *world) signInFrom(peer, username, secret string) int {
	return w.request(request{
		method: http.MethodPost, path: "/api/v1/auth/sign-in", peer: peer, body: credentials(username, secret),
	}).Code
}

func TestLimiter_SignInByAddressAndAccount(t *testing.T) {
	w := newWorld(t, deps())
	w.clock.step = 0

	// One address, many names.
	for i := range 10 {
		if got := w.signInFrom("192.0.2.1:1", "nobody"+strings.Repeat("a", i), password); got != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, got)
		}
	}
	address := w.signInFrom("192.0.2.1:2", "owner", password)
	// Many addresses, one name, however it is written.
	for i := range 10 {
		name := []string{"owner", "OWNER", " Owner "}[i%3]
		if got := w.signInFrom("198.51.100."+string(rune('1'+i%9))+":1", name, "not the password"); got != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, got)
		}
	}
	refused := w.request(request{
		method: http.MethodPost, path: "/api/v1/auth/sign-in", peer: "203.0.113.1:1", body: credentials("owner", password),
	})
	unknownToo := 0
	for i := range 11 {
		unknownToo = w.signInFrom("203.0.113."+string(rune('1'+i%9))+":1", "ghost", password)
	}
	w.clock.step = 90 * time.Second
	later := w.signInFrom("203.0.113.50:1", "owner", password)

	if address != http.StatusTooManyRequests || unknownToo != http.StatusTooManyRequests || later != http.StatusOK {
		t.Errorf("address %d, unknown name %d, later %d", address, unknownToo, later)
	}
	expect(t, "account", refused, http.StatusTooManyRequests, `"rate_limited"`)
	if refused.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
}

func TestLimiter_SetupByAddress(t *testing.T) {
	w := emptyWorld(t, deps())
	w.clock.step = 0
	guess := func(peer string) int {
		return w.request(request{
			method: http.MethodPost, path: "/api/v1/setup", peer: peer,
			body: body(map[string]string{"setupToken": "guess", "username": "owner", "password": password}),
		}).Code
	}

	for range 5 {
		if got := guess("192.0.2.1:1"); got != http.StatusForbidden {
			t.Fatalf("guess = %d", got)
		}
	}

	if sixth, other := guess("192.0.2.1:2"), guess("192.0.2.2:1"); sixth != http.StatusTooManyRequests || other != http.StatusForbidden {
		t.Errorf("sixth %d, another address %d", sixth, other)
	}
}
