package inbound

import (
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	// maxKeys bounds each limiter's table.
	maxKeys = 10_000
	// sweepEvery bounds how often a full table is searched for room, so that a
	// flood of new keys cannot make every call pay for the search.
	sweepEvery = time.Second
	ipv6Prefix = 64
)

// Limiter counts calls per key, in a table of bounded size.
type Limiter struct {
	limit Limit
	max   int
	now   func() time.Time

	mu      sync.Mutex
	buckets map[string]*rate.Limiter
	swept   time.Time
}

// NewLimiter allows each key what limit says, remembering at most max keys.
// now is time.Now when nil.
func NewLimiter(limit Limit, max int, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	if limit.Burst == 0 {
		limit.Burst = limit.Requests
	}
	return &Limiter{limit: limit, max: max, now: now, buckets: map[string]*rate.Limiter{}}
}

// Take counts one call by key. It returns zero when the call may proceed, else
// how long to wait. A refused call uses no allowance. A new key is refused
// while the table is full: forgetting a count to make room would let a caller
// with many keys clear their own.
func (l *Limiter) Take(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	bucket := l.buckets[key]
	if bucket == nil {
		if !l.room(now) {
			return sweepEvery
		}
		bucket = rate.NewLimiter(rate.Every(l.limit.Per/time.Duration(l.limit.Requests)), l.limit.Burst)
		l.buckets[key] = bucket
	}
	reservation := bucket.ReserveN(now, 1)
	wait := reservation.DelayFrom(now)
	if wait > 0 {
		reservation.CancelAt(now)
	}
	return wait
}

// room reports whether a key can be added, first dropping the buckets that are
// whole again: they hold nothing a new bucket would not.
func (l *Limiter) room(now time.Time) bool {
	if len(l.buckets) < l.max {
		return true
	}
	if now.Sub(l.swept) < sweepEvery {
		return false
	}
	l.swept = now
	for key, bucket := range l.buckets {
		if bucket.TokensAt(now) >= float64(l.limit.Burst) {
			delete(l.buckets, key)
		}
	}
	return len(l.buckets) < l.max
}

// AddressKey is the key a client address is counted under. An IPv6 host
// commonly holds a whole /64, so that is what is counted.
func AddressKey(addr netip.Addr) string {
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		// Prefix fails only for a length the address cannot have.
		prefix, _ := addr.Prefix(ipv6Prefix)
		return prefix.String()
	}
	return addr.String()
}
