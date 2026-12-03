package web_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/version"
	"github.com/vavallee/tallyfin/internal/web"
)

func get(t *testing.T, deps web.Deps, path, host string) *httptest.ResponseRecorder {
	t.Helper()
	r, err := inbound.New(inbound.Config{
		Routes: web.Routes(deps), AllowedHosts: []string{"stats.example"}, Logger: deps.Logger,
		Authenticate: func(*http.Request) (authz.Principal, error) { return admin, nil },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	req.Host = host
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHealthz_AnswersWhateverTheChecksSay(t *testing.T) {
	deps := web.Deps{Ready: map[string]web.Check{"database": func(context.Context) error { return errors.New("down") }}}

	w := get(t, deps, "/healthz", "10.1.2.3:8080") // probes use any Host

	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"status":"ok"}` {
		t.Errorf("healthz = %d %s", w.Code, w.Body)
	}
}

func TestReadyz_OK(t *testing.T) {
	deps := web.Deps{Ready: map[string]web.Check{"cache": web.WritableDir(t.TempDir())}}

	w := get(t, deps, "/readyz", "10.1.2.3:8080")

	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"status":"ready"}` {
		t.Errorf("readyz = %d %s", w.Code, w.Body)
	}
}

// The reason is logged and not sent: the route has no authentication.
func notReady(t *testing.T, name string, check web.Check) {
	t.Helper()
	var logged bytes.Buffer
	deps := web.Deps{Logger: slog.New(slog.NewTextHandler(&logged, nil)), Ready: map[string]web.Check{name: check}}

	w := get(t, deps, "/readyz", "stats.example")

	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"code":"not_ready"`) ||
		strings.Contains(w.Body.String(), name) {
		t.Errorf("readyz = %d %s", w.Code, w.Body)
	}
	if !strings.Contains(logged.String(), name) {
		t.Errorf("log = %s", logged.String())
	}
}

func TestReadyz_FailsWhenDatabaseUnreachable(t *testing.T) {
	notReady(t, "database", func(context.Context) error { return errors.New("connection refused") })
}

func TestReadyz_FailsWhenCachePathReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only directory")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // G302: a directory for the test
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // G302: restored for removal

	notReady(t, "cache", web.WritableDir(dir))
}

func TestWritableDir_MissingDirectoryFailsAndNothingIsLeftBehind(t *testing.T) {
	dir := t.TempDir()

	missing := web.WritableDir(filepath.Join(dir, "gone"))(t.Context())
	present := web.WritableDir(dir)(t.Context())
	left, err := os.ReadDir(dir)

	if missing == nil || present != nil || err != nil || len(left) != 0 {
		t.Errorf("missing %v, present %v, left %v", missing, present, left)
	}
}

func TestSystemInfo(t *testing.T) {
	deps := web.Deps{Version: version.Info{Version: "1.2.3", Commit: "abc1234"}}

	w := get(t, deps, "/api/v1/system/info", "stats.example")
	rebound := get(t, deps, "/api/v1/system/info", "rebound.example")

	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"version":"1.2.3","commit":"abc1234"}` {
		t.Errorf("info = %d %s", w.Code, w.Body)
	}
	if rebound.Code != http.StatusMisdirectedRequest {
		t.Errorf("info under another Host = %d", rebound.Code)
	}
}
