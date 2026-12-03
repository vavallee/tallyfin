package inbound_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

func exposition(t *testing.T, registry *prometheus.Registry) string {
	t.Helper()
	w := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{DisableCompression: true}).
		ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	return w.Body.String()
}

func noContent(w http.ResponseWriter, _ *http.Request) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func observed(t *testing.T, level slog.Level) (*inbound.Router, *prometheus.Registry, *strings.Builder) {
	t.Helper()
	registry, log := prometheus.NewRegistry(), &strings.Builder{}
	r, err := inbound.New(inbound.Config{
		Metrics: registry, Logger: slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: level})),
		AllowedHosts: []string{"example.com"},
		Routes: []inbound.Route{
			{Method: "GET", Path: "/items/{id}", Handle: noContent, Roles: []authz.Role{authz.User}, Data: authz.NoData},
			{Method: "GET", Path: "/healthz", Handle: noContent},
			{Method: "GET", Path: "/readyz", Handle: func(http.ResponseWriter, *http.Request) error { panic("boom") }},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return r, registry, log
}

func send(r *inbound.Router, method, path string) {
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), method, path, nil))
}

// Labels come from the route table, so a caller cannot create time series.
func TestMetrics_RequestsCountedByRoutePattern(t *testing.T) {
	r, registry, _ := observed(t, slog.LevelInfo)

	send(r, "GET", "/healthz")
	send(r, "GET", "/items/private-title")
	send(r, "GET", "/readyz")
	send(r, "GET", "/no/such/secret-path")
	send(r, "BREW", "/healthz")
	got := exposition(t, registry)

	for _, want := range []string{
		`tallyfin_http_requests_total{method="GET",route="/healthz",status="204"} 1`,
		`tallyfin_http_requests_total{method="GET",route="/items/{id}",status="401"} 1`,
		`tallyfin_http_requests_total{method="GET",route="/readyz",status="500"} 1`,
		`tallyfin_http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`method="other",route="unmatched"`,
		`tallyfin_http_request_duration_seconds_count{method="GET",route="/healthz"} 1`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
	if strings.Contains(got, "private-title") || strings.Contains(got, "secret-path") || strings.Contains(got, "BREW") {
		t.Errorf("a caller's text became a label:\n%s", got)
	}
}

func TestLog_RequestLineOnlyAtDebugAndWithoutThePath(t *testing.T) {
	quiet, _, atInfo := observed(t, slog.LevelInfo)
	loud, _, atDebug := observed(t, slog.LevelDebug)

	send(quiet, "GET", "/healthz")
	send(loud, "GET", "/items/private-title")

	if strings.Contains(atInfo.String(), `"msg":"request"`) {
		t.Errorf("at info: %s", atInfo)
	}
	got := atDebug.String()
	if !strings.Contains(got, `"msg":"request"`) || !strings.Contains(got, `"route":"/items/{id}"`) ||
		!strings.Contains(got, `"status":401`) || !strings.Contains(got, `"request_id"`) || strings.Contains(got, "private-title") {
		t.Errorf("at debug: %s", got)
	}
}

func TestNetworks_OpenARouteOnlyToDirectCallersFromThem(t *testing.T) {
	r, err := inbound.New(inbound.Config{
		CredentialLess: func(context.Context) bool { return false }, // as after setup
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.9.0.1/32")},
		AllowedHosts:   []string{"stats.example"},
		Authenticate: func(req *http.Request) (authz.Principal, error) {
			if req.Header.Get("Authorization") != "" {
				return authz.Principal{}, inbound.ErrBadCredential
			}
			return authz.Principal{}, nil
		},
		Routes: []inbound.Route{{
			Method: "GET", Path: "/metrics", Handle: noContent, Data: authz.NoData,
			Networks: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16"), netip.MustParsePrefix("fd00:1::/64")},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		peer, host string
		header     [2]string
		want       int
	}{
		"listed":                 {peer: "10.1.2.3:5", host: "10.0.0.9:8080", want: 204},
		"listed, IPv6 host":      {peer: "[fd00:1::2]:5", host: "[fd00:2::1]:8080", want: 204},
		"listed, known name":     {peer: "10.1.2.3:5", host: "stats.example", want: 204},
		"listed, unknown name":   {peer: "10.1.2.3:5", host: "rebound.example", want: 401},
		"not listed":             {peer: "10.2.0.1:5", host: "10.0.0.9", want: 401},
		"unlisted proxy":         {peer: "10.1.2.3:5", host: "10.0.0.9", header: [2]string{"X-Forwarded-For", "203.0.113.5"}, want: 401},
		"unlisted proxy, rfc":    {peer: "10.1.2.3:5", host: "10.0.0.9", header: [2]string{"Forwarded", "for=203.0.113.5"}, want: 401},
		"via proxy, listed":      {peer: "10.9.0.1:5", host: "10.0.0.9", header: [2]string{"X-Forwarded-For", "10.1.2.3"}, want: 204},
		"via proxy, outside":     {peer: "10.9.0.1:5", host: "10.0.0.9", header: [2]string{"X-Forwarded-For", "203.0.113.5"}, want: 401},
		"listed, bad credential": {peer: "10.1.2.3:5", host: "10.0.0.9", header: [2]string{"Authorization", "Bearer x"}, want: 401},
	} {
		req := httptest.NewRequestWithContext(context.Background(), "GET", "/metrics", nil)
		req.RemoteAddr, req.Host = c.peer, c.host
		if c.header[0] != "" {
			req.Header.Set(c.header[0], c.header[1])
		}
		w := httptest.NewRecorder()

		r.ServeHTTP(w, req)

		if w.Code != c.want {
			t.Errorf("%s: %d, want %d", name, w.Code, c.want)
		}
	}
}
