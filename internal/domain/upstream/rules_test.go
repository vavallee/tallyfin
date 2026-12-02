package upstream_test

import (
	"slices"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
)

var now = time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)

func header(pairs ...string) map[string][]string {
	h := map[string][]string{}
	for pair := range slices.Chunk(pairs, 2) {
		h[pair[0]] = []string{pair[1]}
	}
	return h
}

func TestClassify(t *testing.T) {
	retryDate := now.Add(20 * time.Second).Format("Mon, 02 Jan 2006 15:04:05 GMT")
	cases := map[string]struct {
		answer upstream.Answer
		want   upstream.Verdict
	}{
		"200":          {upstream.Answer{Status: 200}, upstream.Verdict{Outcome: upstream.OK}},
		"204":          {upstream.Answer{Status: 204}, upstream.Verdict{Outcome: upstream.OK}},
		"304":          {upstream.Answer{Status: 304}, upstream.Verdict{Outcome: upstream.NotModified}},
		"401":          {upstream.Answer{Status: 401}, upstream.Verdict{Outcome: upstream.CredentialRejected}},
		"403 required": {upstream.Answer{Status: 403, CredentialMustReach: true}, upstream.Verdict{Outcome: upstream.CredentialRejected}},
		"403 other":    {upstream.Answer{Status: 403}, upstream.Verdict{Outcome: upstream.Invalid}},
		"404":          {upstream.Answer{Status: 404}, upstream.Verdict{Outcome: upstream.NotFound}},
		"400":          {upstream.Answer{Status: 400}, upstream.Verdict{Outcome: upstream.Invalid}},
		"429": {upstream.Answer{Status: 429},
			upstream.Verdict{Outcome: upstream.RateLimited, Retry: true, HoldFor: 5 * time.Second}},
		"429 with seconds": {upstream.Answer{Status: 429, Header: header("Retry-After", "7")},
			upstream.Verdict{Outcome: upstream.RateLimited, Retry: true, HoldFor: 7 * time.Second}},
		"429 with a long wait is clamped": {upstream.Answer{Status: 429, Header: header("Retry-After", "86400")},
			upstream.Verdict{Outcome: upstream.RateLimited, Retry: true, HoldFor: time.Minute}},
		"503 with Retry-After": {upstream.Answer{Status: 503, Header: header("Retry-After", retryDate)},
			upstream.Verdict{Outcome: upstream.RateLimited, Retry: true, HoldFor: 20 * time.Second}},
		"503": {upstream.Answer{Status: 503}, upstream.Verdict{Outcome: upstream.Unavailable, Retry: true}},
		"502": {upstream.Answer{Status: 502}, upstream.Verdict{Outcome: upstream.Unavailable, Retry: true}},
		"504": {upstream.Answer{Status: 504}, upstream.Verdict{Outcome: upstream.Unavailable, Retry: true}},
		"500": {upstream.Answer{Status: 500}, upstream.Verdict{Outcome: upstream.Unavailable}},
		"200 with a rate-limit body": {upstream.Answer{Status: 200, Refusal: upstream.RefusedForRate},
			upstream.Verdict{Outcome: upstream.RateLimited, Retry: true, HoldFor: 5 * time.Second}},
		"quota body": {upstream.Answer{Status: 403, Refusal: upstream.RefusedForQuota},
			upstream.Verdict{Outcome: upstream.QuotaExhausted, HoldFor: 12 * time.Hour}},
		"remaining zero on a refusal": {upstream.Answer{Status: 403, Header: header("Ratelimit-Remaining", "0", "Ratelimit-Reset", "9")},
			upstream.Verdict{Outcome: upstream.RateLimited, Retry: true, HoldFor: 9 * time.Second}},
		// The request was served: keep the answer, and hold the next one.
		"remaining zero on success": {upstream.Answer{Status: 200, Header: header("X-Ratelimit-Remaining", "0", "X-Ratelimit-Reset", "9")},
			upstream.Verdict{Outcome: upstream.OK, HoldFor: 9 * time.Second}},
		"startup page": {upstream.Answer{Status: 200, Body: []byte("<html>Migrating"), NonJSONMeansUpgrade: true},
			upstream.Verdict{Outcome: upstream.ServerUpgrading}},
		"startup page with 503": {upstream.Answer{Status: 503, Body: []byte("<html>"), NonJSONMeansUpgrade: true},
			upstream.Verdict{Outcome: upstream.ServerUpgrading}},
		"JSON from that endpoint": {upstream.Answer{Status: 200, Body: []byte(`{"Id":"x"}`), NonJSONMeansUpgrade: true},
			upstream.Verdict{Outcome: upstream.OK}},
	}
	for name, tc := range cases {
		if got := upstream.Classify(tc.answer, now); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

func TestRetryDelay_GrowsWithJitterAndHonoursTheHold(t *testing.T) {
	for attempt, want := range map[int]time.Duration{1: 500 * time.Millisecond, 2: time.Second, 3: 2 * time.Second, 10: 8 * time.Second} {
		low, high := upstream.RetryDelay(attempt, 0, 0), upstream.RetryDelay(attempt, 0, 1)
		if low != want/2 || high != want {
			t.Errorf("attempt %d: %v to %v, want %v to %v", attempt, low, high, want/2, want)
		}
	}
	if got := upstream.RetryDelay(1, 30*time.Second, 0); got != 30*time.Second {
		t.Errorf("with a hold: %v", got)
	}
}

func breakerPolicy() upstream.Policy {
	return upstream.Policy{BreakerThreshold: 3, BreakerOpen: 30 * time.Second, BreakerMaxOpen: 100 * time.Second}
}

func TestBreaker_OpenHalfOpenClosed(t *testing.T) {
	var b upstream.Breaker
	p, at := breakerPolicy(), now
	for range 2 {
		b.Failure(p, at)
	}
	if !b.Allow(at) || b.State(at) != upstream.Closed {
		t.Fatal("opened before the threshold")
	}
	b.Failure(p, at)
	if b.Allow(at.Add(29*time.Second)) || b.State(at) != upstream.Open {
		t.Fatal("not open at the threshold")
	}

	// Half open: one probe only.
	at = at.Add(30 * time.Second)
	if b.State(at) != upstream.HalfOpen || !b.Allow(at) || b.Allow(at) {
		t.Fatal("half-open did not allow exactly one probe")
	}
	// A failed probe opens for twice as long, up to the maximum.
	for _, wait := range []time.Duration{60 * time.Second, 100 * time.Second, 100 * time.Second} {
		b.Failure(p, at)
		if b.Allow(at.Add(wait - time.Second)) {
			t.Fatalf("closed before %v", wait)
		}
		at = at.Add(wait)
		if !b.Allow(at) {
			t.Fatalf("no probe after %v", wait)
		}
	}
	b.Success()
	if b.State(at) != upstream.Closed || b.Failures != 0 || !b.Allow(at) || !b.Allow(at) {
		t.Error("success did not close the breaker")
	}
}

func TestBreaker_AbandonedProbeCanBeRetried(t *testing.T) {
	var b upstream.Breaker
	p := breakerPolicy()
	for range 3 {
		b.Failure(p, now)
	}
	later := now.Add(time.Minute)

	first := b.Allow(later)
	b.Abandon()

	if !first || !b.Allow(later) {
		t.Error("an abandoned probe blocked the next one")
	}
}

func TestPolicyFor_Defaults(t *testing.T) {
	jellyfin, err := upstream.PolicyFor("jellyfin", nil, 8096)
	if err != nil {
		t.Fatal(err)
	}
	notify, err := upstream.PolicyFor("notify:webhook", nil, 8443)
	if err != nil {
		t.Fatal(err)
	}

	if jellyfin.Timeout != 15*time.Second || jellyfin.BodyCap != 8<<20 || jellyfin.Concurrency != 4 ||
		jellyfin.RatePerSecond != 10 || jellyfin.Attempts != 3 || jellyfin.SameOriginHops != 0 ||
		len(jellyfin.AllowedPorts) != 0 || !jellyfin.NeedsCredential || jellyfin.BreakerOpen != 30*time.Second {
		t.Errorf("jellyfin = %+v", jellyfin)
	}
	if notify.Timeout != 10*time.Second || notify.BodyCap != 64<<10 || notify.Concurrency != 2 ||
		notify.RatePerSecond != 1 || notify.Burst != 5 || notify.Attempts != 1 || notify.SameOriginHops != 3 ||
		!slices.Equal(notify.AllowedPorts, []uint16{80, 443, 8443}) || notify.NeedsCredential ||
		notify.BreakerOpen != time.Minute {
		t.Errorf("notify = %+v", notify)
	}
}

func TestPolicyFor_Overrides(t *testing.T) {
	got, err := upstream.PolicyFor("jellyfin", []byte(`{"timeout_ms":2000,"daily_quota":5,"concurrency":1,"allowed_ports":[8096]}`), 8096)

	if err != nil || got.Timeout != 2*time.Second || got.DailyQuota != 5 || got.Concurrency != 1 ||
		!slices.Equal(got.AllowedPorts, []uint16{8096}) || got.BodyCap != 8<<20 {
		t.Errorf("PolicyFor = %+v, %v", got, err)
	}
}

func TestPolicyFor_RefusesUnknownKeysKindsAndUnsafeValues(t *testing.T) {
	for name, tc := range map[string]struct{ kind, overrides string }{
		"unknown kind":     {"ftp", `{}`},
		"unknown key":      {"jellyfin", `{"insecure_skip_verify":true}`},
		"not JSON":         {"jellyfin", `{`},
		"zero concurrency": {"jellyfin", `{"concurrency":0}`},
		"zero rate":        {"jellyfin", `{"rate_per_second":0}`},
		"no timeout":       {"jellyfin", `{"timeout_ms":0}`},
		"no body cap":      {"jellyfin", `{"body_cap":0}`},
		"no attempts":      {"jellyfin", `{"attempts":0}`},
	} {
		if _, err := upstream.PolicyFor(tc.kind, []byte(tc.overrides), 80); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
