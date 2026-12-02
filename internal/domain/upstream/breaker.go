package upstream

import "time"

// State reports whether the breaker is closed, half-open or open at now.
func (b Breaker) State(now time.Time) BreakerState {
	switch {
	case b.OpenUntil.IsZero():
		return Closed
	case now.Before(b.OpenUntil):
		return Open
	}
	return HalfOpen
}

// Allow reports whether a request may be sent. When half-open it allows one
// probe until that probe reports back.
func (b *Breaker) Allow(now time.Time) bool {
	switch b.State(now) {
	case Closed:
		return true
	case HalfOpen:
		if !b.probing {
			b.probing = true
			return true
		}
	}
	return false
}

// Success records an answer from the upstream and closes the breaker.
func (b *Breaker) Success() { *b = Breaker{} }

// Abandon records that an allowed request ended without telling anything about
// the upstream.
func (b *Breaker) Abandon() { b.probing = false }

// Failure records an unavailable upstream. The breaker opens at the threshold;
// each failed probe doubles the wait, up to the maximum.
func (b *Breaker) Failure(p Policy, now time.Time) {
	switch b.State(now) {
	case Open: // a request that was already in flight
		return
	case HalfOpen:
		b.Interval = min(2*b.Interval, p.BreakerMaxOpen)
	case Closed:
		if b.Failures++; b.Failures < p.BreakerThreshold {
			return
		}
		b.Interval = p.BreakerOpen
	}
	b.OpenUntil = now.Add(b.Interval)
	b.probing = false
}
