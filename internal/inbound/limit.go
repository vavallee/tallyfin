package inbound

import (
	"net/http"
	"strconv"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// Limit allows a number of calls in a period. The zero Limit allows any
// number.
type Limit struct {
	Requests int
	Per      time.Duration
	Burst    int // calls that may come at once; Requests when zero
}

// The classes every route that asks for a credential falls into
// (docs/ARCHITECTURE.md 3.5).
var (
	// addressLimit is counted before authentication, whatever the method.
	addressLimit = Limit{Requests: 20, Per: time.Second, Burst: 60}
	readLimit    = Limit{Requests: 20, Per: time.Second, Burst: 60}
	writeLimit   = Limit{Requests: 5, Per: time.Second, Burst: 20}
)

// limiters are the tables shared by all routes.
type limiters struct{ address, read, write *Limiter }

func newLimiters(now func() time.Time) limiters {
	return limiters{
		address: NewLimiter(addressLimit, maxKeys, now),
		read:    NewLimiter(readLimit, maxKeys, now),
		write:   NewLimiter(writeLimit, maxKeys, now),
	}
}

// RateLimited is the refusal for a call that must wait.
func RateLimited(wait time.Duration) *Problem {
	return &Problem{
		Status: http.StatusTooManyRequests, Code: "rate_limited",
		Detail: "Too many requests. Try again later.", RetryAfter: wait,
	}
}

func retryAfterSeconds(wait time.Duration) string {
	return strconv.FormatInt(int64((wait+time.Second-1)/time.Second), 10)
}

// limitAddress counts calls per client address, ahead of authentication: a
// flood of bad credentials or guesses stops before the account store.
func (rt *Router) limitAddress(route Route, next http.Handler) http.Handler {
	var tables []*Limiter
	if !authz.Public(route.Method, route.Path) {
		tables = append(tables, rt.limits.address)
	}
	if route.AddressLimit != (Limit{}) {
		tables = append(tables, NewLimiter(route.AddressLimit, maxKeys, rt.cfg.Now))
	}
	if tables == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := AddressKey(ClientFrom(r.Context()).Addr)
		for _, table := range tables {
			if wait := table.Take(key); wait > 0 {
				rt.fail(w, r, RateLimited(wait))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimit counts what an authenticated caller does: by class per token or
// account, and per account for a route that declares its own limit.
func (rt *Router) rateLimit(route Route, next http.Handler) http.Handler {
	class := rt.limits.write
	if route.Method == http.MethodGet || route.Method == http.MethodHead || route.Method == http.MethodOptions {
		class = rt.limits.read
	}
	var own *Limiter
	if route.Limit != (Limit{}) {
		own = NewLimiter(route.Limit, maxKeys, rt.cfg.Now)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal := PrincipalFrom(r.Context())
		if principal.AccountID == 0 { // a public route
			next.ServeHTTP(w, r)
			return
		}
		account := "account " + strconv.FormatInt(principal.AccountID, 10)
		caller := account
		if principal.Method == authz.Token {
			caller = "token " + strconv.FormatInt(principal.TokenID, 10)
		}
		wait := class.Take(caller)
		if wait == 0 && own != nil {
			wait = own.Take(account)
		}
		if wait > 0 {
			rt.fail(w, r, RateLimited(wait))
			return
		}
		next.ServeHTTP(w, r)
	})
}
