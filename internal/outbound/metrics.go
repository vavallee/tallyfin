package outbound

import (
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
)

// metrics are labelled by upstream id and kind, never by URL (B44).
type metrics struct {
	manager  *Manager
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	retries  *prometheus.CounterVec

	hold, breaker, quota *prometheus.Desc // read from the state when scraped
}

func newMetrics(registry prometheus.Registerer, manager *Manager) (*metrics, error) {
	gauge := func(name, help string) *prometheus.Desc {
		return prometheus.NewDesc("tallyfin_upstream_"+name, help, []string{"upstream"}, nil)
	}
	m := &metrics{
		manager: manager,
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tallyfin_upstream_requests_total", Help: "Requests sent, by outcome.",
		}, []string{"upstream", "kind", "outcome"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "tallyfin_upstream_request_duration_seconds", Help: "Time to send a request and read its body.",
		}, []string{"upstream", "kind"}),
		retries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tallyfin_upstream_retries_total", Help: "Requests sent again.",
		}, []string{"upstream", "kind"}),
		hold:    gauge("hold_active", "1 while a hold stops requests."),
		breaker: gauge("breaker_state", "0 closed, 1 half-open, 2 open."),
		quota:   gauge("quota_remaining", "Requests left today; +Inf without a quota."),
	}
	return m, errors.Join(registry.Register(m.requests), registry.Register(m.duration),
		registry.Register(m.retries), registry.Register(m))
}

func (t *target) labels() []string { return []string{strconv.FormatInt(t.id, 10), t.kind} }

func (m *metrics) observe(t *target, outcome upstream.Outcome, took time.Duration) {
	m.requests.WithLabelValues(append(t.labels(), string(outcome))...).Inc()
	m.duration.WithLabelValues(t.labels()...).Observe(took.Seconds())
}

// Describe implements prometheus.Collector.
func (m *metrics) Describe(ch chan<- *prometheus.Desc) {
	ch <- m.hold
	ch <- m.breaker
	ch <- m.quota
}

// Collect implements prometheus.Collector.
func (m *metrics) Collect(ch chan<- prometheus.Metric) {
	m.manager.mu.Lock()
	entries := make(map[int64]*entry, len(m.manager.entries))
	for id, e := range m.manager.entries {
		entries[id] = e
	}
	m.manager.mu.Unlock()
	now := m.manager.cfg.Clock.Now()
	for id, e := range entries {
		m.collectOne(ch, strconv.FormatInt(id, 10), e, now)
	}
}

func (m *metrics) collectOne(ch chan<- prometheus.Metric, id string, e *entry, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	held := 0.0
	if now.Before(e.state.HoldUntil) {
		held = 1
	}
	remaining := math.Inf(1)
	if e.policy.DailyQuota > 0 {
		used := e.state.QuotaUsed
		if e.state.QuotaDay != day(now) {
			used = 0
		}
		remaining = float64(max(e.policy.DailyQuota-used, 0))
	}
	send := func(desc *prometheus.Desc, value float64) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, id)
	}
	send(m.hold, held)
	send(m.breaker, float64(e.state.Breaker.State(now)))
	send(m.quota, remaining)
}
