package upstream

import (
	"encoding/json"
	"strconv"
	"time"
)

const (
	maxHold     = time.Minute     // the longest a Retry-After is honoured (B4)
	defaultHold = 5 * time.Second // a refusal that names no wait

	firstRetryDelay = 500 * time.Millisecond
	maxRetryDelay   = 8 * time.Second
)

// Classify turns a response into a verdict. Every form of refusal is
// recognised here and nowhere else (B23).
func Classify(a Answer, now time.Time) Verdict {
	switch {
	case a.NonJSONMeansUpgrade && (a.Status == 200 || a.Status == 503) && !json.Valid(a.Body):
		return Verdict{Outcome: ServerUpgrading}
	case a.Refusal == RefusedForQuota:
		return Verdict{Outcome: QuotaExhausted, HoldFor: untilNextDay(now)}
	case rateLimited(a):
		return Verdict{Outcome: RateLimited, Retry: true, HoldFor: holdFor(a.Header, now)}
	case a.Status >= 200 && a.Status < 300:
		return success(a, now)
	}
	return failure(a)
}

func rateLimited(a Answer) bool {
	switch a.Status {
	case 429:
		return true
	case 503:
		return first(a.Header, "Retry-After") != "" || exhausted(a.Header)
	case 403:
		return exhausted(a.Header) || a.Refusal == RefusedForRate
	}
	return a.Refusal == RefusedForRate
}

// success keeps a served request even when it used the last of an allowance,
// and holds the next one.
func success(a Answer, now time.Time) Verdict {
	v := Verdict{Outcome: OK}
	if exhausted(a.Header) {
		v.HoldFor = holdFor(a.Header, now)
	}
	return v
}

func failure(a Answer) Verdict {
	switch {
	case a.Status == 304:
		return Verdict{Outcome: NotModified}
	case a.Status == 401, a.Status == 403 && a.CredentialMustReach:
		return Verdict{Outcome: CredentialRejected}
	case a.Status == 404:
		return Verdict{Outcome: NotFound}
	case a.Status == 502, a.Status == 503, a.Status == 504:
		return Verdict{Outcome: Unavailable, Retry: true}
	case a.Status >= 500:
		return Verdict{Outcome: Unavailable}
	}
	return Verdict{Outcome: Invalid}
}

func first(header map[string][]string, names ...string) string {
	for _, name := range names {
		if values := header[name]; len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

func exhausted(header map[string][]string) bool {
	return first(header, "Ratelimit-Remaining", "X-Ratelimit-Remaining") == "0"
}

// holdFor reads how long the upstream asked for, clamped to maxHold.
func holdFor(header map[string][]string, now time.Time) time.Duration {
	asked := first(header, "Retry-After", "X-Ratelimit-Reset-After", "Ratelimit-Reset", "X-Ratelimit-Reset")
	if seconds, err := strconv.ParseFloat(asked, 64); err == nil && seconds >= 0 {
		return min(time.Duration(min(seconds, maxHold.Seconds())*float64(time.Second)), maxHold)
	}
	if date, err := time.Parse(time.RFC1123, asked); err == nil {
		return min(max(date.Sub(now), 0), maxHold)
	}
	return defaultHold
}

func untilNextDay(now time.Time) time.Duration {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day()+1, 0, 0, 0, 0, time.UTC).Sub(utc)
}

// RetryDelay is the wait after the given attempt (from 1): exponential with
// jitter, random in [0,1], and never shorter than the upstream's hold.
func RetryDelay(attempt int, hold time.Duration, random float64) time.Duration {
	delay := firstRetryDelay
	for i := 1; i < attempt && delay < maxRetryDelay; i++ {
		delay *= 2
	}
	delay = min(delay, maxRetryDelay)
	jittered := delay/2 + time.Duration(random*float64(delay/2))
	return max(jittered, hold)
}
