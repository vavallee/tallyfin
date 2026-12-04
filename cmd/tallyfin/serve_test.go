package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/outbound"
)

// recorder notes the order in which components start and stop.
type recorder struct {
	mu    sync.Mutex
	steps []string
}

func (r *recorder) component(name string, startErr error) component {
	note := func(step string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.steps = append(r.steps, step+" "+name)
	}
	return component{
		name:  name,
		start: func(context.Context) error { note("start"); return startErr },
		stop:  func(ctx context.Context) error { note("stop"); return ctx.Err() },
	}
}

func (r *recorder) parts() parts {
	return parts{
		database: r.component("database", nil), jobs: r.component("jobs", nil),
		ingest: r.component("ingest", nil), http: r.component("http", nil),
	}
}

func TestShutdown_HTTPThenIngestThenJobsThenPool(t *testing.T) {
	var r recorder
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := lifecycle(ctx, r.parts(), nil)

	want := []string{
		"start database", "start jobs", "start ingest", "start http",
		"stop http", "stop ingest", "stop jobs", "stop database",
	}
	if err != nil || !slices.Equal(r.steps, want) {
		t.Errorf("steps = %v (%v), want %v", r.steps, err, want)
	}
}

func TestStartup_FailureStopsWhatStarted(t *testing.T) {
	var r recorder
	broken := errors.New("no ingest")
	p := r.parts()
	p.ingest = r.component("ingest", broken)

	err := lifecycle(t.Context(), p, nil)

	want := []string{"start database", "start jobs", "start ingest", "stop jobs", "stop database"}
	if !errors.Is(err, broken) || !slices.Equal(r.steps, want) {
		t.Errorf("steps = %v, %v", r.steps, err)
	}
}

func TestShutdown_AfterTheServerFails(t *testing.T) {
	var r recorder
	broken := errors.New("listener closed")
	failed := make(chan error, 1)
	failed <- broken

	err := lifecycle(t.Context(), r.parts(), failed)

	if !errors.Is(err, broken) || len(r.steps) != 8 {
		t.Errorf("steps = %v, %v", r.steps, err)
	}
}

// output is a log the test reads while serve writes it.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

func listen(t *testing.T, addr string) net.Listener {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l := listen(t, "127.0.0.1:0")
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

func serveEnv(t *testing.T, databaseURL string) map[string]string {
	t.Helper()
	return map[string]string{
		"TALLYFIN_DATABASE_URL": databaseURL,
		"TALLYFIN_KEYRING":      keyringValue("k1"),
		"TALLYFIN_SESSION_KEY":  "c2Vzc2lvbi1rZXktc2Vzc2lvbi1rZXktc2Vzc2lvbiE=", // gitleaks:allow (a made-up test value)
		"TALLYFIN_CACHE_DIR":    t.TempDir(),
		"TALLYFIN_EXPORT_DIR":   t.TempDir(),
		"TALLYFIN_HTTP_ADDR":    freeAddr(t),
	}
}

type running struct {
	addr    string
	log     *output
	console *output
	stop    func() error
}

var quiet = streams{out: io.Discard, console: io.Discard}

// startServe runs serve until it is ready.
func startServe(t *testing.T, vars map[string]string) running {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	log, console := &output{}, &output{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"serve"}, env(vars), streams{out: log, console: console}) }()
	deadline := time.Now().Add(20 * time.Second)
	// Its own log line first: freeAddr lets the port go, so another package's
	// test server can take it and answer the healthcheck.
	for !strings.Contains(log.String(), `"msg":"listening"`) || run(ctx, []string{"healthcheck"}, env(vars), quiet) != nil {
		select {
		case err := <-done:
			t.Fatalf("serve stopped: %v\n%s", err, log)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("serve never became ready:\n%s", log)
		}
	}
	return running{vars["TALLYFIN_HTTP_ADDR"], log, console, func() error { cancel(); return <-done }}
}

func fetch(t *testing.T, url string) (int, string) {
	t.Helper()
	client, err := outbound.NewClient(outbound.Config{
		Policy: netpolicy.OperatorService, Timeout: 5 * time.Second, BodyCap: 1 << 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	return resp.Status, string(resp.Body)
}

func TestServe_MigratesServesAndStops(t *testing.T) {
	s := startServe(t, serveEnv(t, schemaURL(t)))

	status, body := fetch(t, "http://"+s.addr+"/api/v1/system/info")
	err := s.stop()

	// A new database has no owner, so only setup answers.
	if status != http.StatusConflict || !strings.Contains(body, `"setup_required"`) || err != nil {
		t.Errorf("info = %d %s, stop = %v", status, body, err)
	}
	for _, want := range []string{"009_library_deleted.sql", "listening", "stopped"} {
		if !strings.Contains(s.log.String(), want) {
			t.Errorf("log does not mention %q:\n%s", want, s.log)
		}
	}
}

// C22: with no upstream configured nothing leaves the process. Everything that
// can connect goes through internal/outbound, which counts. The test waits on
// the log, because a readiness probe would itself be counted.
func TestDefaultInstall_ZeroOutboundRequests(t *testing.T) {
	vars := serveEnv(t, schemaURL(t))
	before := outbound.Dials()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	log := &output{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"serve"}, env(vars), streams{out: log, console: io.Discard}) }()
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(log.String(), "listening"); {
		if time.Now().After(deadline) {
			t.Fatalf("serve never listened:\n%s", log)
		}
		time.Sleep(20 * time.Millisecond)
	}

	time.Sleep(200 * time.Millisecond)
	cancel()
	err := <-done

	if dialled := outbound.Dials() - before; dialled != 0 || err != nil {
		t.Errorf("%d dials from an idle install (%v)", dialled, err)
	}
}

func TestServe_RefusesPendingMigrationsWhenNotAllowedToApplyThem(t *testing.T) {
	vars := serveEnv(t, schemaURL(t))
	vars["TALLYFIN_MIGRATE_ON_START"] = "false"

	err := run(t.Context(), []string{"serve"}, env(vars), quiet)

	if err == nil || !strings.Contains(err.Error(), "pending") {
		t.Errorf("serve = %v", err)
	}
}

func TestServe_ReportsAnAddressInUse(t *testing.T) {
	vars := serveEnv(t, schemaURL(t))
	l := listen(t, vars["TALLYFIN_HTTP_ADDR"])
	defer func() { _ = l.Close() }()

	err := run(t.Context(), []string{"serve"}, env(vars), quiet)

	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Errorf("serve = %v", err)
	}
}

func TestServe_NeedsValidConfiguration(t *testing.T) {
	err := run(t.Context(), []string{"serve"}, env(nil), quiet)

	if err == nil || !strings.Contains(err.Error(), "TALLYFIN_KEYRING is required") {
		t.Errorf("serve = %v", err)
	}
}

func TestHealthcheck_FailsWhenNothingAnswers(t *testing.T) {
	err := run(t.Context(), []string{"healthcheck"}, env(map[string]string{"TALLYFIN_HTTP_ADDR": freeAddr(t)}), quiet)

	if err == nil {
		t.Error("healthcheck succeeded with no server")
	}
}
