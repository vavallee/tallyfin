package upstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func jellyfinDefaults() Policy {
	return Policy{
		Timeout: 15 * time.Second, BodyCap: 8 << 20, Concurrency: 4, RatePerSecond: 10, Burst: 10,
		Attempts: 3, BreakerThreshold: 5, BreakerOpen: 30 * time.Second, BreakerMaxOpen: 5 * time.Minute,
		NeedsCredential: true, MessageCap: 1 << 20,
	}
}

// notifyDefaults makes one attempt: the delivery job does the retrying.
func notifyDefaults(configuredPort uint16) Policy {
	return Policy{
		Timeout: 10 * time.Second, BodyCap: 64 << 10, Concurrency: 2, RatePerSecond: 1, Burst: 5,
		Attempts: 1, AllowedPorts: []uint16{80, 443, configuredPort}, SameOriginHops: 3,
		BreakerThreshold: 5, BreakerOpen: time.Minute, BreakerMaxOpen: 30 * time.Minute,
	}
}

// overrides is what the administrator may change; absent fields keep the
// default. There is no field that weakens certificate verification.
type overrides struct {
	TimeoutMS        *int64    `json:"timeout_ms"`
	BodyCap          *int64    `json:"body_cap"`
	Concurrency      *int      `json:"concurrency"`
	RatePerSecond    *float64  `json:"rate_per_second"`
	Burst            *int      `json:"burst"`
	DailyQuota       *int      `json:"daily_quota"`
	Attempts         *int      `json:"attempts"`
	AllowedPorts     *[]uint16 `json:"allowed_ports"`
	SameOriginHops   *int      `json:"same_origin_hops"`
	CABundle         *string   `json:"ca_bundle"`
	MessageCap       *int64    `json:"message_cap"`
	BreakerThreshold *int      `json:"breaker_threshold"`
	BreakerOpenMS    *int64    `json:"breaker_open_ms"`
	BreakerMaxOpenMS *int64    `json:"breaker_max_open_ms"`
}

func set[T any](field *T, value *T) {
	if value != nil {
		*field = *value
	}
}

func setDuration(field *time.Duration, ms *int64) {
	if ms != nil {
		*field = time.Duration(*ms) * time.Millisecond
	}
}

func (o overrides) apply(p *Policy) {
	setDuration(&p.Timeout, o.TimeoutMS)
	set(&p.BodyCap, o.BodyCap)
	set(&p.Concurrency, o.Concurrency)
	set(&p.RatePerSecond, o.RatePerSecond)
	set(&p.Burst, o.Burst)
	set(&p.DailyQuota, o.DailyQuota)
	set(&p.Attempts, o.Attempts)
	set(&p.AllowedPorts, o.AllowedPorts)
	set(&p.SameOriginHops, o.SameOriginHops)
	set(&p.CABundle, o.CABundle)
	set(&p.MessageCap, o.MessageCap)
	set(&p.BreakerThreshold, o.BreakerThreshold)
	setDuration(&p.BreakerOpen, o.BreakerOpenMS)
	setDuration(&p.BreakerMaxOpen, o.BreakerMaxOpenMS)
}

func (p Policy) validate() error {
	positive := p.Timeout > 0 && p.BodyCap > 0 && p.Concurrency > 0 && p.RatePerSecond > 0 &&
		p.Burst > 0 && p.Attempts > 0 && p.BreakerThreshold > 0 && p.BreakerOpen > 0
	if !positive || p.MessageCap < 0 || p.DailyQuota < 0 || p.SameOriginHops < 0 || p.BreakerMaxOpen < p.BreakerOpen {
		return errors.New("upstream policy has a limit out of range")
	}
	return nil
}

// PolicyFor returns the defaults of kind with the stored overrides applied.
// configuredPort is the port of the upstream's URL.
func PolicyFor(kind string, stored []byte, configuredPort uint16) (Policy, error) {
	var p Policy
	switch {
	case kind == "jellyfin":
		p = jellyfinDefaults()
	case strings.HasPrefix(kind, "notify:"):
		p = notifyDefaults(configuredPort)
	default:
		return Policy{}, fmt.Errorf("unknown upstream kind %q", kind)
	}
	if len(stored) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(stored))
		decoder.DisallowUnknownFields()
		var o overrides
		if err := decoder.Decode(&o); err != nil {
			return Policy{}, fmt.Errorf("upstream policy: %w", err)
		}
		o.apply(&p)
	}
	return p, p.validate()
}
