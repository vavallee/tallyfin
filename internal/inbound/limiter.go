package inbound

import (
	"net/netip"
	"time"
)

// Limiter counts calls per key, in a table of bounded size.
type Limiter struct{}

// NewLimiter allows each key what limit says, remembering at most maxKeys
// keys. now is time.Now when nil.
func NewLimiter(limit Limit, maxKeys int, now func() time.Time) *Limiter { return &Limiter{} }

// Take counts one call by key. It returns zero when the call may proceed, else
// how long to wait.
func (l *Limiter) Take(key string) time.Duration { return 0 }

// AddressKey is the key a client address is counted under.
func AddressKey(addr netip.Addr) string { return "" }
