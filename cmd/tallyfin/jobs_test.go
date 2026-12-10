package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

// B37: a job still running when HTTP has stopped finishes, and records that it
// did, before the pool closes.
func TestJobs_DrainedAfterHTTPStopsBeforePoolCloses(t *testing.T) {
	pool := testdb.New(t)
	queue := store.NewJobs(pool)
	var steps []string
	started, finish := make(chan struct{}), make(chan struct{})
	runner, err := jobs.New(jobs.Config{
		Store: queue, Poll: 10 * time.Millisecond, Grace: 5 * time.Second,
		Kinds: []jobs.Kind{{Name: "k", Timeout: time.Minute, MaxAttempts: 1, Concurrency: 1,
			Run: func(context.Context, []byte) error {
				close(started)
				<-finish
				steps = append(steps, "job finished")
				return nil
			}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var status string
	r := recorder{}
	p := r.parts()
	p.jobs = component{"jobs", runner.Start, runner.Stop}
	p.http = component{"http", r.component("http", nil).start, func(context.Context) error {
		steps = append(steps, "http stopped")
		time.AfterFunc(50*time.Millisecond, func() { close(finish) })
		return nil
	}}
	p.database.stop = func(ctx context.Context) error {
		steps = append(steps, "pool closing")
		return pool.QueryRow(ctx, `select status from job`).Scan(&status)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- lifecycle(ctx, p, nil) }()
	if _, err := runner.Enqueue(t.Context(), "k", "", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not start")
	}
	cancel()

	select {
	case err = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("shutdown did not finish")
	}

	want := []string{"http stopped", "job finished", "pool closing"}
	if err != nil || !slices.Equal(steps, want) || status != jobs.Done {
		t.Errorf("steps %v, status %q, %v", steps, status, err)
	}
}

func TestServe_RunsRetentionAndShowsIt(t *testing.T) {
	vars := serveEnv(t, schemaURL(t))
	s := startServe(t, vars)
	c := &client{t: t, base: "http://" + s.addr}
	c.call(http.MethodPost, "/api/v1/setup",
		map[string]string{"setupToken": setupToken(t, s.console.String()), "username": "owner", "password": ownerPassword})
	c.call(http.MethodPost, "/api/v1/auth/sign-in", map[string]string{"username": "owner", "password": ownerPassword})

	var body string
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(body, `"lastStatus":"done"`) && time.Now().Before(deadline) {
		_, body = c.call(http.MethodGet, "/api/v1/system/jobs", nil)
		<-time.After(100 * time.Millisecond)
	}
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(body, `"kind":"catalogue"`) || !strings.Contains(body, `"kind":"catalogue.recent"`) {
		t.Errorf("the catalogue is not scheduled: %s", body)
	}
	if !strings.Contains(body, `"kind":"retention"`) || !strings.Contains(body, `"lastStatus":"done"`) {
		t.Errorf("jobs = %s\n%s", body, s.log.String())
	}
}

func TestServe_RegroupsWhenAsked(t *testing.T) {
	s := startServe(t, serveEnv(t, schemaURL(t)))
	c := &client{t: t, base: "http://" + s.addr}
	c.call(http.MethodPost, "/api/v1/setup",
		map[string]string{"setupToken": setupToken(t, s.console.String()), "username": "owner", "password": ownerPassword})
	c.call(http.MethodPost, "/api/v1/auth/sign-in", map[string]string{"username": "owner", "password": ownerPassword})

	status, body := c.call(http.MethodPost, "/api/v1/maintenance/regroup", nil)

	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(s.log.String(), "history regrouped") && time.Now().Before(deadline) {
		<-time.After(100 * time.Millisecond)
	}
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusAccepted || !strings.Contains(s.log.String(), "history regrouped") {
		t.Errorf("%d %s\n%s", status, body, s.log.String())
	}
}
