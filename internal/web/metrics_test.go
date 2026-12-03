package web_test

import (
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/redact"
	"github.com/vavallee/tallyfin/internal/web"
)

func metricsDeps(networks ...netip.Prefix) web.Deps {
	d := deps()
	d.Metrics, d.MetricsNetworks = prometheus.NewRegistry(), networks
	return d
}

func scrape(w *world, header map[string]string, peer string) (int, string, string) {
	rec := w.request(request{method: http.MethodGet, path: "/metrics", header: header, peer: peer})
	return rec.Code, rec.Header().Get("Content-Type"), rec.Body.String()
}

func TestMetrics_AnonymousRefused(t *testing.T) {
	w := newWorld(t, metricsDeps())

	code, _, body := scrape(w, nil, "")

	if code != http.StatusUnauthorized || strings.Contains(body, "tallyfin_http") {
		t.Errorf("%d %s", code, body)
	}
}

func TestMetrics_TokenWithMetricsReadAllowed(t *testing.T) {
	w := newWorld(t, metricsDeps())
	w.as("anonymous", http.MethodGet, "/healthz")
	good, _ := w.mint(w.ids["admin"], "scraper", "metrics:read")
	other, _ := w.mint(w.ids["admin"], "other", "stats:read")

	code, kind, body := scrape(w, bearer(good), "")
	refused, _, _ := scrape(w, bearer(other), "")

	if code != http.StatusOK || !strings.HasPrefix(kind, "text/plain") ||
		!strings.Contains(body, `tallyfin_http_requests_total{method="GET",route="/healthz",status="200"} 1`) {
		t.Errorf("%d %s %s", code, kind, body)
	}
	if refused != http.StatusForbidden {
		t.Errorf("without the scope: %d", refused)
	}
}

func TestMetrics_AllowlistedNetworkAllowed(t *testing.T) {
	w := newWorld(t, metricsDeps(netip.MustParsePrefix("10.1.0.0/16")))

	listed, _, _ := scrape(w, nil, "10.1.2.3:4000")
	outside, _, _ := scrape(w, nil, "10.2.0.1:4000")
	// The allowlist opens /metrics and nothing else.
	elsewhere := w.request(request{method: http.MethodGet, path: "/api/v1/system/info", peer: "10.1.2.3:4000"})

	if listed != http.StatusOK || outside != http.StatusUnauthorized || elsewhere.Code != http.StatusUnauthorized {
		t.Errorf("listed %d, outside %d, another route %d", listed, outside, elsewhere.Code)
	}
}

func TestLog_DebugLevelChangesWithoutRestart(t *testing.T) {
	out := &strings.Builder{}
	d := deps()
	d.LogLevel = new(slog.LevelVar)
	d.Logger = redact.NewLogger(out, d.LogLevel)
	w := newWorld(t, d)
	d.Logger.Debug("before")

	before := w.as("admin", http.MethodGet, "/api/v1/system/log")
	changed := w.request(request{method: http.MethodPut, path: "/api/v1/system/log", body: `{"level":"debug"}`, cookies: w.signedIn("admin")})
	d.Logger.Debug("after")
	after := w.as("admin", http.MethodGet, "/api/v1/system/log")
	trail := w.as("admin", http.MethodGet, "/api/v1/audit")

	expect(t, "before", before, http.StatusOK, `"level":"info"`)
	expect(t, "change", changed, http.StatusOK, `"level":"debug"`)
	expect(t, "after", after, http.StatusOK, `"level":"debug"`)
	expect(t, "audit", trail, http.StatusOK, `"target":"log level debug"`)
	if strings.Contains(out.String(), `"msg":"before"`) || !strings.Contains(out.String(), `"msg":"after"`) {
		t.Errorf("log:\n%s", out)
	}
}

func TestLogLevel_UnknownIsRefused(t *testing.T) {
	w := newWorld(t, deps())
	cookies := w.signedIn("admin")

	for _, body := range []string{`{"level":"trace"}`, `{"level":""}`, `{"level":"info+4"}`, `{}`} {
		got := w.request(request{method: http.MethodPut, path: "/api/v1/system/log", body: body, cookies: cookies})

		expect(t, body, got, http.StatusBadRequest, "validation_failed")
	}
}

func TestSignIn_SuccessIsLoggedWithTheUsername(t *testing.T) {
	out := &strings.Builder{}
	d := deps()
	d.Logger = redact.NewLogger(out, slog.LevelInfo)
	w := newWorld(t, d)

	w.request(request{method: http.MethodPost, path: "/api/v1/auth/sign-in", body: `{"username":"Owner","password":"` + password + `"}`})

	if !strings.Contains(out.String(), `"msg":"signed in"`) || !strings.Contains(out.String(), `"username":"owner"`) {
		t.Errorf("log:\n%s", out)
	}
}
