package inbound_test

import (
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

// fakeClock moves only when told to.
type fakeClock struct {
	mu sync.Mutex
	at time.Time
}

func newClock() *fakeClock { return &fakeClock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

func publicPost(limit inbound.Limit) inbound.Route {
	return inbound.Route{Method: http.MethodPost, Path: "/api/v1/setup", Handle: ok, AddressLimit: limit}
}

// allowed counts how many of n calls the router lets through.
func allowed(r *inbound.Router, n int, c call) int {
	passed := 0
	for range n {
		if serve(r, c).Code != http.StatusTooManyRequests {
			passed++
		}
	}
	return passed
}

func TestLimiter_429CarriesRetryAfter(t *testing.T) {
	clock := newClock()
	r := router(t, inbound.Config{Now: clock.now, Routes: []inbound.Route{publicPost(inbound.Limit{Requests: 2, Per: time.Hour})}})
	c := call{method: http.MethodPost, target: "/api/v1/setup"}

	passed := allowed(r, 2, c)
	refused := serve(r, c)
	expectProblem(t, refused, http.StatusTooManyRequests, "rate_limited")
	wait, err := strconv.Atoi(refused.Header().Get("Retry-After"))
	clock.advance(time.Duration(wait) * time.Second)

	if passed != 2 || err != nil || wait != 1800 {
		t.Errorf("passed %d, Retry-After %q", passed, refused.Header().Get("Retry-After"))
	}
	if got := allowed(r, 3, c); got != 1 {
		t.Errorf("after waiting as told, %d of 3 passed", got)
	}
}

func TestLimiter_IPv6KeyedBySlash64(t *testing.T) {
	same := func(a, b string) bool {
		return inbound.AddressKey(netip.MustParseAddr(a)) == inbound.AddressKey(netip.MustParseAddr(b))
	}
	if !same("2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff") || same("2001:db8:1:2::1", "2001:db8:1:3::1") ||
		same("192.0.2.1", "192.0.2.2") || !same("192.0.2.1", "::ffff:192.0.2.1") || !same("fe80::1%eth0", "fe80::2%eth1") {
		t.Error("addresses are not grouped by IPv6 /64")
	}
	r := router(t, inbound.Config{Now: newClock().now, Routes: []inbound.Route{publicPost(inbound.Limit{Requests: 1, Per: time.Hour})}})
	from := func(peer string) int {
		return serve(r, call{method: http.MethodPost, target: "/api/v1/setup", peer: peer}).Code
	}

	got := []int{from("[2001:db8::1]:1"), from("[2001:db8::2]:2"), from("[2001:db8:0:1::1]:3")}

	if got[0] != http.StatusOK || got[1] != http.StatusTooManyRequests || got[2] != http.StatusOK {
		t.Errorf("statuses %v", got)
	}
}

// A full table refuses new keys rather than forgetting the counts it holds.
func TestLimiter_FullTableFailsClosed(t *testing.T) {
	clock := newClock()
	l := inbound.NewLimiter(inbound.Limit{Requests: 2, Per: time.Minute}, 3, clock.now)
	for _, key := range []string{"a", "b", "c"} {
		if wait := l.Take(key); wait != 0 {
			t.Fatalf("%s waits %v", key, wait)
		}
	}

	newcomer, known := l.Take("d"), l.Take("a")
	spent := l.Take("a")
	clock.advance(31 * time.Second) // b and c are whole again, a is not
	later, stillSpent := l.Take("d"), l.Take("a")
	second := l.Take("a")

	if newcomer <= 0 || known != 0 || spent <= 0 {
		t.Errorf("full: newcomer %v, known %v, spent %v", newcomer, known, spent)
	}
	if later != 0 || stillSpent != 0 || second <= 0 {
		t.Errorf("later: newcomer %v, a %v then %v", later, stillSpent, second)
	}
}

// B16: callers arriving together cannot all see the last allowance.
func TestLimiter_AcquireIsAtomic(t *testing.T) {
	l := inbound.NewLimiter(inbound.Limit{Requests: 10, Per: time.Hour}, 10, newClock().now)
	results := make(chan time.Duration, 100)
	for range cap(results) {
		go func() { results <- l.Take("k") }()
	}

	passed := 0
	for range cap(results) {
		if <-results == 0 {
			passed++
		}
	}

	if passed != 10 {
		t.Errorf("%d passed, want 10", passed)
	}
}

// tokenOrAccount authenticates "token <id>" and "account <id>".
func tokenOrAccount(r *http.Request) (authz.Principal, error) {
	kind, id := r.Header.Get("X-Kind"), r.Header.Get("X-Id")
	n, _ := strconv.ParseInt(id, 10, 64)
	switch kind {
	case "token":
		return authz.Principal{AccountID: 1, Role: authz.Admin, Method: authz.Token, TokenID: n, Scopes: authz.Scopes()}, nil
	case "account":
		return authz.Principal{AccountID: n, Role: authz.Admin, Method: authz.Session}, nil
	case "bad":
		return authz.Principal{}, inbound.ErrBadCredential
	}
	return authz.Principal{}, nil
}

func by(method, kind, id, peer string) call {
	return call{method: method, peer: peer, header: map[string]string{"X-Kind": kind, "X-Id": id}}
}

func limitedRouter(t *testing.T, clock *fakeClock, authenticate func(*http.Request) (authz.Principal, error)) *inbound.Router {
	t.Helper()
	read := get("/x", ok)
	read.Scope = authz.AnyToken
	write := inbound.Route{Method: http.MethodPost, Path: "/x", Handle: ok, Scope: "history:write", Data: authz.NoData}
	return router(t, inbound.Config{
		Now: clock.now, Authenticate: authenticate, VerifyCSRF: func(*http.Request) bool { return true },
		Routes: []inbound.Route{read, write, {Method: http.MethodGet, Path: "/healthz", Handle: ok, AnyHost: true}},
	})
}

func TestLimiter_ReadAndWriteByTokenOrAccount(t *testing.T) {
	for method, burst := range map[string]int{http.MethodGet: 60, http.MethodPost: 20} {
		clock := newClock()
		r := limitedRouter(t, clock, tokenOrAccount)
		// Different addresses, so only the principal's limit is met.
		spend := func(kind, id string, n int) int {
			passed := 0
			for i := range n {
				peer := "192.0." + id + "." + strconv.Itoa(i%250) + ":1"
				passed += allowed(r, 1, by(method, kind, id, peer))
			}
			return passed
		}

		first, other, account := spend("token", "1", burst+5), spend("token", "2", 1), spend("account", "3", burst+5)
		clock.advance(time.Second)
		refilled := spend("token", "1", burst)

		perSecond := map[string]int{http.MethodGet: 20, http.MethodPost: 5}[method]
		if first != burst || other != 1 || account != burst || refilled != perSecond {
			t.Errorf("%s: token %d, other token %d, account %d, after a second %d", method, first, other, account, refilled)
		}
	}
}

// Counted before authentication, so a flood of bad credentials stops reaching
// the account store.
func TestLimiter_AddressIsCountedBeforeAuthentication(t *testing.T) {
	asked := 0
	r := limitedRouter(t, newClock(), func(req *http.Request) (authz.Principal, error) {
		asked++
		return tokenOrAccount(req)
	})

	passed := allowed(r, 100, by(http.MethodGet, "bad", "", "192.0.2.1:1"))
	good := serve(r, by(http.MethodGet, "account", "1", "192.0.2.1:1"))
	elsewhere := serve(r, by(http.MethodGet, "account", "1", "192.0.2.2:1"))

	if passed != 60 || asked != 61 || good.Code != http.StatusTooManyRequests || elsewhere.Code != http.StatusOK {
		t.Errorf("passed %d, asked %d, same address %d, other %d", passed, asked, good.Code, elsewhere.Code)
	}
}

func TestLimiter_ProbesAreNotLimited(t *testing.T) {
	r := limitedRouter(t, newClock(), tokenOrAccount)

	if got := allowed(r, 500, call{target: "/healthz"}); got != 500 {
		t.Errorf("%d of 500 probes passed", got)
	}
}

func TestRouter_RefusesALimitThatCannotBeCounted(t *testing.T) {
	for _, limit := range []inbound.Limit{{Requests: 1}, {Per: time.Hour}, {Requests: -1, Per: time.Hour}, {Requests: 1, Per: time.Hour, Burst: -1}} {
		for _, route := range []inbound.Route{
			publicPost(limit),
			{Method: http.MethodPost, Path: "/x", Handle: ok, Data: authz.NoData, Limit: limit},
		} {
			if _, err := inbound.New(inbound.Config{Routes: []inbound.Route{route}}); err == nil {
				t.Errorf("%s accepted %+v", route.Path, limit)
			}
		}
	}
}
