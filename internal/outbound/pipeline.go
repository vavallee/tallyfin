package outbound

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/redact"
)

const maxDetail = 200

// ErrStarting is what Request.Parse returns for a successful answer that says
// the server is not yet serving: the outcome is then ServerUpgrading.
var ErrStarting = errors.New("the server is still starting")

// Request is a call to make on an upstream, relative to its base URL.
type Request struct {
	Method              string // GET when empty
	Path                string
	Query               map[string][]string
	Header              http.Header
	Body                []byte
	CredentialMustReach bool // a 403 here means the credential is wrong
	NonJSONMeansUpgrade bool // a non-JSON answer means the server is upgrading
	// Refusal reads a provider's own refusal from a body.
	Refusal func(status int, body []byte) upstream.Refusal
	// Parse reads a successful body. Success is recorded only if it succeeds.
	Parse func(body []byte) error
}

// Error is a request that did not succeed. Its text never holds the response
// body or the credential.
type Error struct {
	Upstream int64
	Outcome  upstream.Outcome
	Status   int    // zero when nothing was received
	OwnLimit bool   // Tallyfin's own quota, not the upstream's
	Detail   string // a sanitised first line, from Probe only (B8)
	cause    error
}

func failed(id int64, outcome upstream.Outcome, cause error) *Error {
	return &Error{Upstream: id, Outcome: outcome, cause: redact.Error(cause)}
}

func (e *Error) Error() string {
	text := fmt.Sprintf("upstream %d: %s", e.Upstream, e.Outcome)
	if e.Status != 0 {
		text += fmt.Sprintf(" (status %d)", e.Status)
	}
	if e.cause != nil {
		text += ": " + e.cause.Error()
	}
	return text
}

// Unwrap returns the redacted cause.
func (e *Error) Unwrap() error { return e.cause }

// OutcomeOf returns the outcome carried by err, or "" for an error that says
// nothing about an upstream, such as a database failure.
func OutcomeOf(err error) upstream.Outcome {
	var failure *Error
	if errors.As(err, &failure) {
		return failure.Outcome
	}
	return ""
}

// attempt is the result of sending once.
type attempt struct {
	response *Response // nil when nothing was received
	verdict  upstream.Verdict
	err      *Error // nil on success
}

// Do calls an upstream under its policy: breaker, shared hold, concurrency,
// rate, quota, send, classify, record, retry (docs/ARCHITECTURE.md 2.3).
func (m *Manager) Do(ctx context.Context, id int64, req Request) (*Response, error) {
	t, address, err := m.begin(ctx, id, req)
	if err != nil {
		return nil, err
	}
	for n := 1; ; n++ {
		result, err := m.once(ctx, t, address, req)
		if err != nil {
			return nil, err
		}
		if !m.shouldRetry(ctx, t, req, result, n) {
			if result.err != nil {
				return nil, result.err
			}
			return result.response, nil
		}
		m.metrics.retries.WithLabelValues(t.labels()...).Inc()
	}
}

func (m *Manager) begin(ctx context.Context, id int64, req Request) (*target, string, error) {
	t, err := m.prepare(ctx, id)
	if err != nil {
		return nil, "", err
	}
	address, err := t.requestURL(req)
	if err != nil {
		return nil, "", failed(id, upstream.Invalid, err)
	}
	return t, address, nil
}

// once passes the gates and sends one request. Its error is a gate refusing.
func (m *Manager) once(ctx context.Context, t *target, address string, req Request) (attempt, error) {
	release, err := m.pass(ctx, t)
	if err != nil {
		return attempt{}, err
	}
	defer release()
	started := m.cfg.Clock.Now()
	result := m.send(ctx, t, address, req)
	m.metrics.observe(t, result.verdict.Outcome, m.cfg.Clock.Now().Sub(started))
	m.record(ctx, t, result)
	return result, nil
}

// pass goes through every gate in order. The caller releases the concurrency
// slot when it is done with it.
func (m *Manager) pass(ctx context.Context, t *target) (func(), error) {
	if err := m.await(ctx, t); err != nil {
		return nil, err
	}
	release, err := t.limit(ctx)
	if err != nil {
		return nil, err
	}
	if err := m.admit(ctx, t); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// await stops at an open breaker and waits out a shared hold, or returns Held
// at once if the hold outlasts the caller (B3).
func (m *Manager) await(ctx context.Context, t *target) error {
	now := m.cfg.Clock.Now()
	t.entry.mu.Lock()
	open := t.entry.state.Breaker.State(now) == upstream.Open
	until, cause := t.entry.state.HoldUntil, t.entry.state.HoldCause
	t.entry.mu.Unlock()
	if open {
		return failed(t.id, upstream.Unavailable, errors.New("the circuit breaker is open"))
	}
	wait := until.Sub(now)
	if wait <= 0 {
		return nil
	}
	if !m.fits(ctx, wait) {
		return failed(t.id, upstream.Held, fmt.Errorf("held until %s: %s", until.UTC().Format("15:04:05Z"), cause))
	}
	if err := m.cfg.Clock.Sleep(ctx, wait); err != nil {
		return failed(t.id, upstream.Held, err)
	}
	return nil
}

// fits reports whether a wait is short enough to sit through: at most a minute
// and ending before the caller's deadline.
func (m *Manager) fits(ctx context.Context, wait time.Duration) bool {
	deadline, bounded := ctx.Deadline()
	return wait <= time.Minute && (!bounded || m.cfg.Clock.Now().Add(wait).Before(deadline))
}

// limit takes a concurrency slot and then a rate token (B22).
func (t *target) limit(ctx context.Context) (func(), error) {
	select {
	case t.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, failed(t.id, upstream.Held, ctx.Err())
	}
	release := func() { <-t.slots }
	if err := t.limiter.Wait(ctx); err != nil {
		release()
		return nil, failed(t.id, upstream.Held, err)
	}
	return release, nil
}

// admit is the last gate: the breaker's permission, then a quota ticket, taken
// only for a request that is about to be sent.
func (m *Manager) admit(ctx context.Context, t *target) error {
	now := m.cfg.Clock.Now()
	t.entry.mu.Lock()
	defer t.entry.mu.Unlock()
	state := &t.entry.state
	if !state.Breaker.Allow(now) {
		return failed(t.id, upstream.Unavailable, errors.New("the circuit breaker is open"))
	}
	if t.policy.DailyQuota == 0 {
		return nil
	}
	if today := day(now); state.QuotaDay != today {
		state.QuotaDay, state.QuotaUsed = today, 0
	}
	if state.QuotaUsed >= t.policy.DailyQuota {
		state.Breaker.Abandon()
		err := failed(t.id, upstream.QuotaExhausted, errors.New("this install's daily quota for the upstream is used up"))
		err.OwnLimit = true
		return err
	}
	state.QuotaUsed++
	m.save(ctx, t.id, *state)
	return nil
}

func day(now time.Time) string { return now.UTC().Format(time.DateOnly) }

// send makes the HTTP request and classifies what came back.
func (m *Manager) send(ctx context.Context, t *target, address string, req Request) attempt {
	response, err := t.roundTrip(ctx, address, req)
	if err != nil {
		return transportFailure(t.id, err)
	}
	answer := upstream.Answer{
		Status: response.Status, Header: response.Header, Body: response.Body,
		CredentialMustReach: req.CredentialMustReach, NonJSONMeansUpgrade: req.NonJSONMeansUpgrade,
	}
	if req.Refusal != nil {
		answer.Refusal = req.Refusal(response.Status, response.Body)
	}
	return judged(t.id, response, upstream.Classify(answer, m.cfg.Clock.Now()), req)
}

func (t *target) roundTrip(ctx context.Context, address string, req Request) (*Response, error) {
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	out, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, err
	}
	if req.Header != nil {
		out.Header = req.Header.Clone()
	}
	for name, values := range t.header { // the credential wins over the caller
		out.Header[name] = values
	}
	return t.client.Do(out)
}

func transportFailure(id int64, err error) attempt {
	verdict := upstream.Verdict{Outcome: upstream.Unavailable, Retry: true}
	switch {
	case errors.Is(err, netpolicy.ErrAddressRefused), errors.Is(err, ErrPortRefused):
		verdict = upstream.Verdict{Outcome: upstream.Refused}
	case errors.Is(err, ErrBodyTooLarge):
		verdict = upstream.Verdict{Outcome: upstream.TooLarge}
	case errors.Is(err, ErrRedirect), errors.Is(err, netpolicy.ErrInvalidURL):
		verdict = upstream.Verdict{Outcome: upstream.Invalid}
	}
	return attempt{verdict: verdict, err: failed(id, verdict.Outcome, err)}
}

// judged finishes an answered attempt, parsing the body of a success.
func judged(id int64, response *Response, verdict upstream.Verdict, req Request) attempt {
	var cause error
	if verdict.Outcome == upstream.OK && req.Parse != nil {
		if cause = req.Parse(response.Body); cause != nil {
			verdict = parseVerdict(cause)
		}
	}
	response.Outcome = verdict.Outcome
	result := attempt{response: response, verdict: verdict}
	if verdict.Outcome != upstream.OK && verdict.Outcome != upstream.NotModified {
		result.err = failed(id, verdict.Outcome, cause)
		result.err.Status = response.Status
	}
	return result
}

// shouldRetry decides and, if so, waits. Only a request that is safe to repeat
// is retried; a 429 says nothing was done, so it is safe for any method (B4).
func (m *Manager) shouldRetry(ctx context.Context, t *target, req Request, result attempt, n int) bool {
	safe := req.Method == "" || req.Method == http.MethodGet || req.Method == http.MethodHead ||
		result.response != nil && result.response.Status == http.StatusTooManyRequests
	if !result.verdict.Retry || !safe || n >= t.policy.Attempts || ctx.Err() != nil {
		return false
	}
	delay := upstream.RetryDelay(n, result.verdict.HoldFor, rand.Float64()) //nolint:gosec // G404: jitter
	return m.fits(ctx, delay) && m.cfg.Clock.Sleep(ctx, delay) == nil
}

// Probe tests a connection: one attempt that ignores holds, breaker and quota
// and records nothing (B9), but obeys the address policy and the limits.
func (m *Manager) Probe(ctx context.Context, id int64, req Request) (*Response, error) {
	t, address, err := m.begin(ctx, id, req)
	if err != nil {
		return nil, err
	}
	release, err := t.limit(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	started := m.cfg.Clock.Now()
	result := m.send(ctx, t, address, req)
	m.metrics.observe(t, result.verdict.Outcome, m.cfg.Clock.Now().Sub(started))
	if result.verdict.Outcome == upstream.Refused {
		m.cfg.Events.Refused(ctx, id)
	}
	if result.err == nil {
		return result.response, nil
	}
	if result.response != nil {
		result.err.Detail = detail(result.response.Body, t.secret)
	}
	return nil, result.err
}

// detail is the first line of an error body, with the credential and anything
// shaped like a secret removed.
func detail(body []byte, secret string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(body)), "\n")
	if secret != "" {
		line = strings.ReplaceAll(line, secret, "[REDACTED]")
	}
	printable := strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, redact.String(line))
	return string([]rune(printable)[:min(len([]rune(printable)), maxDetail)])
}

func parseVerdict(cause error) upstream.Verdict {
	if errors.Is(cause, ErrStarting) {
		return upstream.Verdict{Outcome: upstream.ServerUpgrading}
	}
	return upstream.Verdict{Outcome: upstream.Invalid}
}
