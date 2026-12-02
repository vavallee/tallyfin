package outbound_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
)

const apiKey = "c4n4ry-api-key" //nolint:gosec // G101: a made-up test value

type memory struct {
	mu      sync.Mutex
	records map[int64]upstream.Record
	states  map[int64]upstream.State
}

func (m *memory) Upstream(_ context.Context, id int64) (upstream.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, found := m.records[id]
	if !found {
		return upstream.Record{}, upstream.ErrNoUpstream
	}
	return record, nil
}

func (m *memory) LoadState(_ context.Context, id int64) (upstream.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.states[id], nil
}

func (m *memory) SaveState(_ context.Context, id int64, s upstream.State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states[id] = s
	return nil
}

func (m *memory) state(id int64) upstream.State {
	s, _ := m.LoadState(context.Background(), id)
	return s
}

// clock moves only when something sleeps or a test advances it.
type clock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	c.sleeps = append(c.sleeps, d)
	return ctx.Err()
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type events struct {
	mu      sync.Mutex
	refused []int64
	health  []upstream.Outcome
}

func (e *events) Refused(_ context.Context, id int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refused = append(e.refused, id)
}

func (e *events) Unhealthy(_ context.Context, _ int64, outcome upstream.Outcome) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.health = append(e.health, outcome)
}

type harness struct {
	store    *memory
	clock    *clock
	events   *events
	registry *prometheus.Registry
	ring     *secretbox.Ring
	macs     *mac.Ring
	manager  *outbound.Manager
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ring, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	macs, err := mac.NewRing(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{
		store:  &memory{records: map[int64]upstream.Record{}, states: map[int64]upstream.State{}},
		clock:  &clock{now: time.Now()},
		events: &events{},
		ring:   ring,
		macs:   macs,
	}
	h.restart(t)
	return h
}

// restart builds a new Manager over the same stored data.
func (h *harness) restart(t *testing.T) {
	t.Helper()
	h.registry = prometheus.NewRegistry()
	manager, err := outbound.NewManager(outbound.ManagerConfig{
		Registry: h.store, States: h.store, Secrets: h.ring, MACs: h.macs,
		Clock: h.clock, Events: h.events, Metrics: h.registry,
		Version: "1.2.3", InstallID: "install-1",
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	h.manager = manager
}

// add registers a Jellyfin upstream at url, with a credential.
func (h *harness) add(t *testing.T, id int64, url, overrides string) {
	t.Helper()
	sealed, err := h.ring.Seal([]byte(apiKey), secretbox.Binding{Type: "jellyfin_api_key", OwnerID: id})
	if err != nil {
		t.Fatal(err)
	}
	h.store.records[id] = upstream.Record{ //nolint:gosec // G101: names a credential type
		ID: id, Kind: "jellyfin", BaseURL: url, AddressPolicy: netpolicy.OperatorService,
		Overrides: []byte(overrides), CredentialType: "jellyfin_api_key",
		KeyID: sealed.KeyID, Ciphertext: sealed.Ciphertext,
	}
}

func (h *harness) do(ctx context.Context, id int64) (*outbound.Response, error) {
	return h.manager.Do(ctx, id, outbound.Request{Path: "/System/Info"})
}

// answers replies with each status in turn, repeating the last.
func answers(statuses ...int) http.HandlerFunc {
	var mu sync.Mutex
	i := 0
	return func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		status := statuses[min(i, len(statuses)-1)]
		i++
		mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{}`)
	}
}

func expect(t *testing.T, err error, want upstream.Outcome) {
	t.Helper()
	if got := outbound.OutcomeOf(err); got != want {
		t.Errorf("outcome = %q (%v), want %q", got, err, want)
	}
}

const single = `{"attempts":1}`

func TestDo_SendsToTheUpstreamWithItsCredential(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.URL.RequestURI()) //nolint:gosec // G705: a test server
	})
	h.add(t, 1, s.URL+"/base", "")

	resp, err := h.manager.Do(t.Context(), 1, outbound.Request{Path: "/Items", Query: map[string][]string{"Limit": {"5"}}})

	if err != nil || string(resp.Body) != "/base/Items?Limit=5" || resp.Outcome != upstream.OK {
		t.Fatalf("Do = %+v, %v", resp, err)
	}
	sent := rec.all()[0].header
	wantAuth := `MediaBrowser Client="tallyfin", Device="tallyfin", DeviceId="install-1", Version="1.2.3", Token="` + apiKey + `"`
	if sent.Get("Authorization") != wantAuth {
		t.Errorf("Authorization = %s", sent.Get("Authorization"))
	}
	if sent.Get("User-Agent") != "tallyfin/1.2.3 (+https://github.com/vavallee/tallyfin)" {
		t.Errorf("User-Agent = %s", sent.Get("User-Agent"))
	}
}

func TestDo_RefusesAPathThatLeavesTheBase(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, ok)
	h.add(t, 1, s.URL+"/base", "")

	for _, path := range []string{"", "Items", "//other.invalid/x", "/../admin", "/a/%2e%2e/b", "/x?y=1", "/x#f"} {
		_, err := h.manager.Do(t.Context(), 1, outbound.Request{Path: path})
		expect(t, err, upstream.Invalid)
	}
	if len(rec.all()) != 0 {
		t.Errorf("sent %v", rec.all())
	}
}

func TestDo_NotConfiguredSendsNothing(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, ok)
	h.add(t, 1, s.URL, "")
	withoutCredential := h.store.records[1]
	withoutCredential.ID, withoutCredential.CredentialType, withoutCredential.Ciphertext = 2, "", nil
	h.store.records[2] = withoutCredential
	copied := h.store.records[1] // a ciphertext moved to another upstream
	copied.ID = 3
	h.store.records[3] = copied

	for _, id := range []int64{2, 3, 99} {
		_, err := h.do(t.Context(), id)
		expect(t, err, upstream.NotConfigured)
	}
	if len(rec.all()) != 0 {
		t.Errorf("sent %d requests", len(rec.all()))
	}
}

func TestDo_RetriesOnly429And502To504AndTransport(t *testing.T) {
	for status, wantRequests := range map[int]int{429: 3, 502: 3, 503: 3, 504: 3, 500: 1, 401: 1, 403: 1, 404: 1, 400: 1, 200: 1} {
		h := newHarness(t)
		s, rec := server(t, answers(status))
		h.add(t, 1, s.URL, "")

		_, _ = h.do(t.Context(), 1)

		if got := len(rec.all()); got != wantRequests {
			t.Errorf("%d: %d requests, want %d", status, got, wantRequests)
		}
	}

	h := newHarness(t)
	h.add(t, 1, "http://127.0.0.1:1", "")
	_, err := h.do(t.Context(), 1)
	expect(t, err, upstream.Unavailable)
	if len(h.clock.sleeps) != 2 {
		t.Errorf("a refused connection: slept %v, want two retries", h.clock.sleeps)
	}
}

func TestDo_RetrySucceeds(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, answers(502, 200))
	h.add(t, 1, s.URL, "")

	resp, err := h.do(t.Context(), 1)

	if err != nil || resp.Outcome != upstream.OK {
		t.Errorf("Do = %v", err)
	}
}

func TestDo_PostIsRetriedOnlyAfter429(t *testing.T) {
	for status, wantRequests := range map[int]int{429: 3, 502: 1, 503: 1} {
		h := newHarness(t)
		s, rec := server(t, answers(status))
		h.add(t, 1, s.URL, "")

		_, _ = h.manager.Do(t.Context(), 1, outbound.Request{Method: http.MethodPost, Path: "/x", Body: []byte("b")})

		if hits := rec.all(); len(hits) != wantRequests || hits[0].body != "b" {
			t.Errorf("%d: %d requests, want %d", status, len(hits), wantRequests)
		}
	}
}

func TestDo_RetryAfterClampedTo60s(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	h.add(t, 1, s.URL, `{"attempts":2}`)

	_, err := h.do(t.Context(), 1)

	expect(t, err, upstream.RateLimited)
	if !slices.Equal(h.clock.sleeps, []time.Duration{time.Minute}) {
		t.Errorf("slept %v, want one minute", h.clock.sleeps)
	}
}

func TestDo_NeverSleepsPastDeadline(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	h.add(t, 1, s.URL, "")
	ctx, cancel := context.WithDeadline(t.Context(), h.clock.Now().Add(10*time.Second))
	defer cancel()

	_, err := h.do(ctx, 1)

	expect(t, err, upstream.RateLimited)
	if len(h.clock.sleeps) != 0 || len(rec.all()) != 1 {
		t.Errorf("slept %v after %d requests", h.clock.sleeps, len(rec.all()))
	}
}

func holdFor(seconds string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", seconds)
		w.WriteHeader(http.StatusTooManyRequests)
	}
}

func TestDo_HoldSharedAcrossCallers(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, holdFor("20"))
	h.add(t, 1, s.URL, single)

	_, _ = h.do(t.Context(), 1)
	_, _ = h.do(t.Context(), 1) // another caller waits out the first one's hold

	if !slices.Equal(h.clock.sleeps, []time.Duration{20 * time.Second}) || len(rec.all()) != 2 {
		t.Errorf("slept %v over %d requests", h.clock.sleeps, len(rec.all()))
	}
}

func TestDo_HoldPastDeadlineReturnsHeldAtOnce(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, holdFor("40"))
	h.add(t, 1, s.URL, single)
	_, _ = h.do(t.Context(), 1)
	ctx, cancel := context.WithDeadline(t.Context(), h.clock.Now().Add(10*time.Second))
	defer cancel()

	_, err := h.do(ctx, 1)

	expect(t, err, upstream.Held)
	if len(h.clock.sleeps) != 0 || len(rec.all()) != 1 {
		t.Errorf("slept %v, %d requests", h.clock.sleeps, len(rec.all()))
	}
}

func TestDo_SuccessRecordedOnlyAfterBodyParsed(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, ok)
	h.add(t, 1, s.URL, "")
	parseError := errors.New("not what was expected")

	_, err := h.manager.Do(t.Context(), 1, outbound.Request{Path: "/x", Parse: func([]byte) error { return parseError }})

	expect(t, err, upstream.Invalid)
	state := h.store.state(1)
	if !errors.Is(err, parseError) || !state.LastSuccess.IsZero() || state.Outcome != upstream.Invalid {
		t.Errorf("err %v, state %+v", err, state)
	}
}

func TestDo_BreakerOpensAndSendsNothing(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, answers(502, 502, 502, 200))
	h.add(t, 1, s.URL, `{"attempts":1,"breaker_threshold":3}`)
	for range 3 {
		_, _ = h.do(t.Context(), 1)
	}

	_, open := h.do(t.Context(), 1)
	sentWhileOpen := len(rec.all())
	h.clock.advance(time.Minute)
	_, halfOpen := h.do(t.Context(), 1)

	expect(t, open, upstream.Unavailable)
	if sentWhileOpen != 3 || halfOpen != nil || len(rec.all()) != 4 {
		t.Errorf("sent %d while open, then %v", sentWhileOpen, halfOpen)
	}
	if !slices.Equal(h.events.health, []upstream.Outcome{upstream.Unavailable}) {
		t.Errorf("unhealthy events = %v, want one", h.events.health)
	}
}

func TestDo_CredentialRejectedNotifiesOnce(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, answers(401, 401, 200, 401))
	h.add(t, 1, s.URL, "")

	for range 4 {
		_, _ = h.do(t.Context(), 1)
	}

	want := []upstream.Outcome{upstream.CredentialRejected, upstream.CredentialRejected}
	if !slices.Equal(h.events.health, want) {
		t.Errorf("events = %v: want one per entry into the failure state", h.events.health)
	}
}

func TestQuota_TakenImmediatelyBeforeSend_ProbeIsFree(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, ok)
	h.add(t, 1, s.URL, `{"daily_quota":2}`)

	// Nothing below reaches the network, so nothing is counted.
	_, _ = h.manager.Do(t.Context(), 1, outbound.Request{Path: "bad"})
	for range 3 {
		if _, err := h.manager.Probe(t.Context(), 1, outbound.Request{Path: "/x"}); err != nil {
			t.Fatalf("Probe: %v", err)
		}
	}
	_, first := h.do(t.Context(), 1)
	_, second := h.do(t.Context(), 1)
	_, third := h.do(t.Context(), 1)

	var failure *outbound.Error
	if first != nil || second != nil || !errors.As(third, &failure) || failure.Outcome != upstream.QuotaExhausted || !failure.OwnLimit {
		t.Errorf("calls = %v, %v, %v", first, second, third)
	}
	if len(rec.all()) != 5 {
		t.Errorf("%d requests, want 3 probes and 2 calls", len(rec.all()))
	}
	h.clock.advance(24 * time.Hour)
	if _, err := h.do(t.Context(), 1); err != nil {
		t.Errorf("the next day: %v", err)
	}
}

func TestProbe_SkipsHoldAndBreakerAndRecordsNothing(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "bad key "+apiKey+" password=hunter2\nsecond line")
	})
	h.add(t, 1, s.URL, "")
	h.store.states[1] = upstream.State{HoldUntil: h.clock.Now().Add(time.Hour), HoldCause: upstream.RateLimited}

	_, err := h.manager.Probe(t.Context(), 1, outbound.Request{Path: "/x"})

	var failure *outbound.Error
	if !errors.As(err, &failure) || failure.Outcome != upstream.Invalid || len(rec.all()) != 1 {
		t.Fatalf("Probe = %v", err)
	}
	if !strings.HasPrefix(failure.Detail, "bad key") || strings.Contains(failure.Detail, apiKey) ||
		strings.Contains(failure.Detail, "hunter2") || strings.Contains(failure.Detail, "second") {
		t.Errorf("Detail = %q", failure.Detail)
	}
	if !h.store.state(1).LastFailure.IsZero() {
		t.Error("a probe changed the upstream's health")
	}
}

func TestDo_ErrorsCarryNeitherBodyNorCredential(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "upstream-detail "+apiKey)
	})
	h.add(t, 1, s.URL, "")

	_, err := h.do(t.Context(), 1)

	if text := fmt.Sprintf("%v %+v", err, err); strings.Contains(text, apiKey) || strings.Contains(text, "upstream-detail") {
		t.Errorf("error = %s", text)
	}
}

func TestDo_RefusedAddressIsReported(t *testing.T) {
	h := newHarness(t)
	h.add(t, 1, "http://169.254.169.254", "")

	_, err := h.do(t.Context(), 1)

	expect(t, err, upstream.Refused)
	if !slices.Equal(h.events.refused, []int64{1}) || len(h.clock.sleeps) != 0 {
		t.Errorf("refused events %v, sleeps %v", h.events.refused, h.clock.sleeps)
	}
}

func TestDo_ConcurrencyCap(t *testing.T) {
	h := newHarness(t)
	var mu sync.Mutex
	inFlight, peak := 0, 0
	s, _ := server(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inFlight++
		peak = max(peak, inFlight)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		ok(w, r)
	})
	h.add(t, 1, s.URL, `{"concurrency":2,"rate_per_second":1000,"burst":100}`)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, _ = h.do(context.Background(), 1) })
	}
	wg.Wait()

	if peak != 2 {
		t.Errorf("peak in flight = %d, want 2", peak)
	}
}

func TestDo_RateLimit(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, ok)
	h.add(t, 1, s.URL, `{"rate_per_second":0.01,"burst":2}`)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	_, first := h.do(ctx, 1)
	_, second := h.do(ctx, 1)
	_, third := h.do(ctx, 1)

	if first != nil || second != nil || third == nil || len(rec.all()) != 2 {
		t.Errorf("calls = %v, %v, %v", first, second, third)
	}
}

func TestDo_PolicyChangeAppliesToTheNextRequest(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, ok)
	h.add(t, 1, s.URL, "")
	_, before := h.do(t.Context(), 1)
	h.add(t, 1, s.URL, `{"body_cap":1}`)

	_, after := h.do(t.Context(), 1)

	if before != nil {
		t.Fatal(before)
	}
	expect(t, after, upstream.TooLarge)
}

func TestState_HoldAndQuotaSurviveRestart(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, holdFor("40"))
	h.add(t, 1, s.URL, `{"attempts":1,"daily_quota":9}`)
	_, _ = h.do(t.Context(), 1)
	h.restart(t)
	ctx, cancel := context.WithDeadline(t.Context(), h.clock.Now().Add(time.Second))
	defer cancel()

	_, err := h.do(ctx, 1)

	expect(t, err, upstream.Held)
	if len(rec.all()) != 1 || h.store.state(1).QuotaUsed != 1 {
		t.Errorf("requests %d, quota used %d", len(rec.all()), h.store.state(1).QuotaUsed)
	}
}

// A hold and a quota belong to a credential, identified by a keyed hash.
func TestState_NewCredentialStartsWithoutTheOldHold(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, answers(429, 200))
	h.add(t, 1, s.URL, single)
	_, _ = h.do(t.Context(), 1)
	before := h.store.state(1).CredentialMAC
	sealed, err := h.ring.Seal([]byte("another-key"), secretbox.Binding{Type: "jellyfin_api_key", OwnerID: 1})
	if err != nil {
		t.Fatal(err)
	}
	record := h.store.records[1]
	record.Ciphertext = sealed.Ciphertext
	h.store.records[1] = record

	_, err = h.do(t.Context(), 1)

	if err != nil || len(h.clock.sleeps) != 0 {
		t.Errorf("err %v, slept %v", err, h.clock.sleeps)
	}
	if len(before) != 32 || slices.Equal(before, h.store.state(1).CredentialMAC) {
		t.Errorf("credential MAC = %x then %x", before, h.store.state(1).CredentialMAC)
	}
}

func TestMetrics_LabelsAreIDsNeverURLs(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, answers(502, 200))
	h.add(t, 7, s.URL, "")
	_, _ = h.do(t.Context(), 7)

	families, err := h.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, family := range families {
		names[family.GetName()] = true
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "upstream" && label.GetValue() != "7" {
					t.Errorf("%s: upstream=%q", family.GetName(), label.GetValue())
				}
				if strings.Contains(label.GetValue(), "127.0.0.1") {
					t.Errorf("%s has a URL in %s", family.GetName(), label.GetName())
				}
			}
		}
	}
	for _, want := range []string{
		"tallyfin_upstream_requests_total", "tallyfin_upstream_request_duration_seconds",
		"tallyfin_upstream_retries_total", "tallyfin_upstream_hold_active",
		"tallyfin_upstream_breaker_state", "tallyfin_upstream_quota_remaining",
	} {
		if !names[want] {
			t.Errorf("no metric %s", want)
		}
	}
}

func TestDo_BaseWithATrailingSlash(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, ok)
	h.add(t, 1, s.URL+"/base/", "")

	_, err := h.do(t.Context(), 1)

	if hits := rec.all(); err != nil || len(hits) != 1 || hits[0].path != "/base/System/Info" {
		t.Errorf("sent %+v, %v", hits, err)
	}
}

func TestProbe_IsCountedAsARequest(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, ok)
	h.add(t, 1, s.URL, "")

	_, err := h.manager.Probe(t.Context(), 1, outbound.Request{Path: "/x"})
	families, gatherErr := h.registry.Gather()

	counted := slices.ContainsFunc(families, func(f *dto.MetricFamily) bool {
		return f.GetName() == "tallyfin_upstream_requests_total"
	})
	if err != nil || gatherErr != nil || !counted {
		t.Errorf("probe not counted: %v, %v", err, gatherErr)
	}
}

func TestDo_ConditionalRequestReturnsNotModified(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, answers(http.StatusNotModified))
	h.add(t, 1, s.URL, "")

	resp, err := h.manager.Do(t.Context(), 1, outbound.Request{
		Path: "/x", Header: http.Header{"If-None-Match": {`"v1"`}},
	})

	if err != nil || resp.Outcome != upstream.NotModified || rec.all()[0].header.Get("If-None-Match") != `"v1"` {
		t.Errorf("Do = %+v, %v", resp, err)
	}
}
