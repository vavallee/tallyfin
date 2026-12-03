// Package upstream holds the rules for talking to a remote party: typed
// outcomes, classification, retry timing, the circuit breaker and the default
// policy of each kind (docs/ARCHITECTURE.md 2.1 to 2.5). It does no I/O.
package upstream

import (
	"errors"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
)

// ErrNoUpstream is what a store returns for an id it does not know.
var ErrNoUpstream = errors.New("no such upstream")

// Outcome is what happened to a request. Callers branch on it, never on text.
type Outcome string

// The outcomes of ARCHITECTURE.md 2.4, and Held for a request that a hold
// stopped before it was sent.
const (
	OK                 Outcome = "ok"
	NotModified        Outcome = "not_modified"
	NotConfigured      Outcome = "not_configured"
	CredentialRejected Outcome = "credential_rejected" //nolint:gosec // G101: an outcome name
	NotFound           Outcome = "not_found"
	RateLimited        Outcome = "rate_limited"
	QuotaExhausted     Outcome = "quota_exhausted"
	Unavailable        Outcome = "unavailable"
	ServerUpgrading    Outcome = "server_upgrading"
	TooLarge           Outcome = "too_large"
	Refused            Outcome = "refused"
	Invalid            Outcome = "invalid"
	Held               Outcome = "held"
)

// Refusal is a provider's own way of saying no, read from a body.
type Refusal int

// The refusals a body can express.
const (
	NoRefusal Refusal = iota
	RefusedForRate
	RefusedForQuota
)

// Answer is what classification looks at in a response.
type Answer struct {
	Status              int
	Header              map[string][]string // canonical names, as net/http keys them
	Body                []byte
	CredentialMustReach bool    // a 403 here means the credential is wrong
	NonJSONMeansUpgrade bool    // the endpoint answers JSON unless upgrading
	Refusal             Refusal // what the provider's body said
}

// Verdict is the classification of an Answer.
type Verdict struct {
	Outcome Outcome
	HoldFor time.Duration // how long every caller should stay away
	Retry   bool          // worth trying again
}

// Breaker is the circuit breaker of one upstream.
type Breaker struct {
	Failures  int           `json:"failures"`
	OpenUntil time.Time     `json:"open_until"`
	Interval  time.Duration `json:"interval"`
	probing   bool
}

// BreakerState is closed, half-open or open.
type BreakerState int

// The breaker states, with the values the metric reports.
const (
	Closed BreakerState = iota
	HalfOpen
	Open
)

// Policy is how one upstream is treated.
type Policy struct {
	Timeout          time.Duration
	BodyCap          int64
	Concurrency      int
	RatePerSecond    float64
	Burst            int
	DailyQuota       int // zero is unlimited
	Attempts         int
	AllowedPorts     []uint16 // empty allows any
	SameOriginHops   int      // zero follows no redirect
	CABundle         string
	MessageCap       int64 // bytes of one websocket message; zero has no websocket
	BreakerThreshold int
	BreakerOpen      time.Duration
	BreakerMaxOpen   time.Duration
	NeedsCredential  bool
}

// Record is a stored upstream, with its credential still encrypted.
type Record struct {
	ID             int64
	Kind           string
	BaseURL        string
	AddressPolicy  netpolicy.Policy
	Overrides      []byte // JSON
	CredentialType string // empty when there is none
	KeyID          string
	Ciphertext     []byte
}

// State is what Tallyfin has learned about an upstream. It is stored apart from
// what the administrator edits (B29).
type State struct {
	Outcome       Outcome
	LastSuccess   time.Time
	LastFailure   time.Time
	HoldUntil     time.Time
	HoldCause     Outcome
	Breaker       Breaker
	QuotaDay      string
	QuotaUsed     int
	CredentialMAC []byte // the credential the hold and quota belong to
}
