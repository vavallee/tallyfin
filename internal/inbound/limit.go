package inbound

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limit allows a number of calls in a period. The zero Limit allows any
// number.
type Limit struct {
	Requests int
	Per      time.Duration
	Burst    int // calls that may come at once; Requests when zero
}

// rateLimit counts calls to one route per account. The table holds at most one
// entry per account, which the database bounds.
func (rt *Router) rateLimit(route Route, next http.Handler) http.Handler {
	if route.Limit == (Limit{}) {
		return next
	}
	var mu sync.Mutex
	buckets := map[int64]*rate.Limiter{}
	bucket := func(account int64) *rate.Limiter {
		mu.Lock()
		defer mu.Unlock()
		if buckets[account] == nil {
			every := route.Limit.Per / time.Duration(route.Limit.Requests)
			buckets[account] = rate.NewLimiter(rate.Every(every), route.Limit.Requests)
		}
		return buckets[account]
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reservation := bucket(PrincipalFrom(r.Context()).AccountID).Reserve()
		if wait := reservation.Delay(); wait > 0 {
			reservation.Cancel() // a refused call uses no allowance
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			rt.fail(w, r, &Problem{Status: http.StatusTooManyRequests, Code: "rate_limited", Detail: "Too many attempts. Try again later."})
			return
		}
		next.ServeHTTP(w, r)
	})
}
