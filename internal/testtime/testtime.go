// Package testtime supplies deterministic clocks for tests.
//
// Production code takes a `now func() time.Time` rather than calling
// time.Now directly, so that ingestion arithmetic (watch time, session
// reconciliation, expiry) is a pure function of its inputs. Tests inject one of
// these instead of sleeping. time.Sleep is banned in this repository's tests:
// it makes them slow when it works and flaky when it does not.
//
// The package lives outside _test.go files because production packages other
// than the one under test need to import it (tests of the service layers do).
package testtime

import (
	"sync"
	"time"
)

// Reference is an arbitrary but fixed instant used as the default epoch. It is
// deliberately not a round number in any timezone, so a test that accidentally
// depends on midnight or on a whole minute fails visibly.
var Reference = time.Date(2026, 3, 14, 15, 9, 26, 0, time.UTC)

// Fixed returns a clock that always reports at. Use it when the test asserts on
// a stored timestamp and the passage of time is irrelevant.
func Fixed(at time.Time) func() time.Time {
	at = at.UTC()
	return func() time.Time { return at }
}

// Stepper is a clock the test advances by hand. It is safe for concurrent use,
// because the code under test often reads the clock from a goroutine while the
// test advances it.
type Stepper struct {
	mu  sync.Mutex
	now time.Time
	// step is added on every read when non-zero. A poll loop that reads the
	// clock once per iteration then sees monotonically increasing time without
	// the test having to interleave Advance calls.
	step time.Duration
}

// NewStepper returns a Stepper starting at start. A zero start uses Reference.
func NewStepper(start time.Time) *Stepper {
	if start.IsZero() {
		start = Reference
	}
	return &Stepper{now: start.UTC()}
}

// AutoStep makes every subsequent Now advance the clock by d after reporting.
func (s *Stepper) AutoStep(d time.Duration) *Stepper {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.step = d
	return s
}

// Now is the clock function to inject. It reports the current instant and then
// applies the auto-step, so the first read is always the start value.
func (s *Stepper) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.now
	s.now = s.now.Add(s.step)
	return at
}

// Advance moves the clock forward. Negative durations are permitted: clock skew
// on the Jellyfin server is a real scenario the ingestion code must survive.
func (s *Stepper) Advance(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = s.now.Add(d)
}

// Set moves the clock to an absolute instant.
func (s *Stepper) Set(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = at.UTC()
}

// Peek reports the current instant without advancing an auto-stepping clock, so
// a test can compute an expected value without perturbing what the code sees.
func (s *Stepper) Peek() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}
