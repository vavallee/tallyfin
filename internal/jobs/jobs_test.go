package jobs_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

type fixture struct {
	t     *testing.T
	pool  *pgxpool.Pool
	store *store.Jobs
	clock *clock
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	return &fixture{t, pool, store.NewJobs(pool), &clock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}
}

func (f *fixture) runner(owner string, kinds ...jobs.Kind) *jobs.Runner {
	f.t.Helper()
	r, err := jobs.New(jobs.Config{Store: f.store, Kinds: kinds, Owner: owner, Now: f.clock.now})
	if err != nil {
		f.t.Fatalf("New: %v", err)
	}
	if err := r.Prepare(f.t.Context()); err != nil {
		f.t.Fatalf("Prepare: %v", err)
	}
	return r
}

func (f *fixture) tick(r *jobs.Runner) {
	f.t.Helper()
	if err := r.Tick(f.t.Context()); err != nil {
		f.t.Fatalf("Tick: %v", err)
	}
	r.Wait()
}

func (f *fixture) enqueue(r *jobs.Runner, kind, key, payload string) bool {
	f.t.Helper()
	queued, err := r.Enqueue(f.t.Context(), kind, key, []byte(payload))
	if err != nil {
		f.t.Fatalf("Enqueue: %v", err)
	}
	return queued
}

type row struct {
	Status   string
	Attempts int
	Error    string
}

func (f *fixture) rows() []row {
	f.t.Helper()
	found, err := f.pool.Query(f.t.Context(), `select status, attempts, coalesce(last_error, '') from job order by id`)
	if err != nil {
		f.t.Fatal(err)
	}
	rows, err := pgx.CollectRows(found, pgx.RowToStructByPos[row])
	if err != nil {
		f.t.Fatal(err)
	}
	return rows
}

func kind(name string, run func(context.Context, []byte) error) jobs.Kind {
	return jobs.Kind{Name: name, Timeout: time.Minute, MaxAttempts: 3, Backoff: time.Minute, Concurrency: 1, Run: run}
}

func succeed(context.Context, []byte) error { return nil }

// await fails the test, rather than hanging it, when ch never delivers.
func await(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not get there")
	}
}

func TestJobs_RunsAQueuedJobWithItsPayload(t *testing.T) {
	f := newFixture(t)
	var got []string
	r := f.runner("a", kind("k", func(_ context.Context, p []byte) error { got = append(got, string(p)); return nil }))
	f.enqueue(r, "k", "", `{"n": 1}`)

	f.tick(r)
	f.tick(r)

	if !slices.Equal(got, []string{`{"n": 1}`}) || !slices.Equal(f.rows(), []row{{Status: jobs.Done}}) {
		t.Errorf("ran %v, rows %v", got, f.rows())
	}
	if _, err := r.Enqueue(t.Context(), "unknown", "", nil); err == nil {
		t.Error("an unregistered kind was queued")
	}
}

func TestJobs_DedupeKeyUniqueWhileQueuedOrRunning(t *testing.T) {
	f := newFixture(t)
	release, running := make(chan struct{}), make(chan struct{})
	r := f.runner("a", kind("k", func(context.Context, []byte) error {
		close(running)
		<-release
		return nil
	}))

	first, queuedTwice := f.enqueue(r, "k", "x", ""), f.enqueue(r, "k", "x", "")
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	await(t, running)
	whileRunning, other := f.enqueue(r, "k", "x", ""), f.enqueue(r, "k", "y", "")
	close(release)
	r.Wait()
	after := f.enqueue(r, "k", "x", "")

	if !first || queuedTwice || whileRunning || !other || !after {
		t.Errorf("first %v, twice %v, running %v, other key %v, after %v", first, queuedTwice, whileRunning, other, after)
	}
}

// The legacy defect: a job whose process was killed blocked its kind forever.
func TestJobs_ExpiredLeaseReturnedToQueueWithAttemptIncremented(t *testing.T) {
	f := newFixture(t)
	ctx, now := t.Context(), f.clock.now()
	for _, job := range []jobs.NewJob{
		{Kind: "again", DedupeKey: "d", MaxAttempts: 3, RunAfter: now},
		{Kind: "once", DedupeKey: "d", MaxAttempts: 1, RunAfter: now},
	} {
		if _, err := f.store.Enqueue(ctx, job); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := f.store.Claim(ctx, job.Kind, "gone", now, now.Add(time.Minute)); !ok || err != nil {
			t.Fatalf("claim %v %v", ok, err)
		}
	}

	early, earlyErr := f.store.Reap(ctx, now.Add(59*time.Second))
	reaped, err := f.store.Reap(ctx, now.Add(time.Minute))
	rows := f.rows()
	lateErr := f.store.Finish(ctx, 1, "gone", jobs.Result{Status: jobs.Done})

	if early != 0 || earlyErr != nil || reaped != 2 || err != nil || lateErr != nil {
		t.Fatalf("early %d %v, reaped %d %v, late %v", early, earlyErr, reaped, err, lateErr)
	}
	if rows[0].Status != jobs.Queued || rows[0].Attempts != 1 || rows[1].Status != jobs.Dead || rows[1].Attempts != 1 {
		t.Errorf("rows = %+v", rows)
	}
	if f.rows()[0].Status != jobs.Queued {
		t.Error("the owner that lost the lease still finished the job")
	}
}

func TestJobs_FailureIsRetriedWithBackoffThenFails(t *testing.T) {
	f := newFixture(t)
	runs := 0
	r := f.runner("a", kind("k", func(context.Context, []byte) error {
		runs++
		return errors.New("fetch http://host/x?api_key=SECRETVALUE0123456789: refused")
	}))
	f.enqueue(r, "k", "", "")
	after := func(d time.Duration) int {
		f.clock.advance(d)
		f.tick(r)
		return runs
	}

	got := []int{after(0), after(59 * time.Second), after(time.Second), after(119 * time.Second), after(time.Second), after(time.Hour)}

	if !slices.Equal(got, []int{1, 1, 2, 2, 3, 3}) {
		t.Errorf("runs after each step = %v", got)
	}
	rows := f.rows()
	if rows[0].Status != jobs.Failed || rows[0].Attempts != 3 || !strings.Contains(rows[0].Error, "refused") ||
		strings.Contains(rows[0].Error, "SECRETVALUE") {
		t.Errorf("row = %+v", rows[0])
	}
}

func TestJobs_TimeoutAndPanicAreFailures(t *testing.T) {
	f := newFixture(t)
	slow := kind("slow", func(ctx context.Context, _ []byte) error { <-ctx.Done(); return ctx.Err() })
	slow.Timeout, slow.MaxAttempts = 20*time.Millisecond, 1
	broken := kind("broken", func(context.Context, []byte) error { panic("boom") })
	broken.MaxAttempts = 1
	r := f.runner("a", slow, broken)
	f.enqueue(r, "slow", "", "")
	f.enqueue(r, "broken", "", "")

	f.tick(r)

	rows := f.rows()
	if rows[0].Status != jobs.Failed || !strings.Contains(rows[0].Error, "deadline") ||
		rows[1].Status != jobs.Failed || !strings.Contains(rows[1].Error, "panic") {
		t.Errorf("rows = %+v", rows)
	}
}

func TestJobs_ConcurrencyPerKind(t *testing.T) {
	f := newFixture(t)
	var running, most atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{}, 5)
	k := kind("k", func(context.Context, []byte) error {
		now := running.Add(1)
		for seen := most.Load(); now > seen && !most.CompareAndSwap(seen, now); seen = most.Load() {
		}
		started <- struct{}{}
		<-release
		running.Add(-1)
		return nil
	})
	k.Concurrency = 2
	r := f.runner("a", k)
	for range 5 {
		f.enqueue(r, "k", "", "")
	}

	for range 3 {
		if err := r.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	claimed := 0
	for _, got := range f.rows() {
		if got.Status == jobs.Running {
			claimed++
		}
	}
	// A row is running before its function is: release only when both are.
	for range 2 {
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatal("two jobs did not start")
		}
	}
	close(release)
	r.Wait()

	if claimed != 2 || most.Load() != 2 {
		t.Errorf("claimed %d, at once %d", claimed, most.Load())
	}
}

// leased runs one job with a short real lease and calls during while it runs.
func (f *fixture) leased(during func(), run func(context.Context) error) {
	f.t.Helper()
	started := make(chan struct{})
	k := kind("k", func(ctx context.Context, _ []byte) error { close(started); return run(ctx) })
	r, err := jobs.New(jobs.Config{Store: f.store, Kinds: []jobs.Kind{k}, Owner: "a", Lease: 300 * time.Millisecond})
	if err != nil {
		f.t.Fatal(err)
	}
	f.enqueue(r, "k", "", "")
	if err := r.Tick(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
	await(f.t, started)
	during()
	r.Wait()
}

func TestJobs_LeaseIsExtendedWhileRunning(t *testing.T) {
	f := newFixture(t)
	finish := make(chan struct{})
	var reaped int64

	f.leased(func() {
		<-time.After(900 * time.Millisecond) // three leases
		var err error
		if reaped, err = f.store.Reap(f.t.Context(), time.Now()); err != nil {
			f.t.Error(err)
		}
		close(finish)
	}, func(context.Context) error {
		select {
		case <-finish:
		case <-time.After(10 * time.Second):
		}
		return nil
	})

	if reaped != 0 || f.rows()[0].Status != jobs.Done {
		t.Errorf("reaped %d, rows %+v", reaped, f.rows())
	}
}

func TestJobs_LosingTheLeaseCancelsTheRun(t *testing.T) {
	f := newFixture(t)
	var cancelled atomic.Bool

	f.leased(func() {
		if _, err := f.pool.Exec(f.t.Context(), `update job set lease_owner = 'another'`); err != nil {
			f.t.Error(err)
		}
	}, func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			cancelled.Store(true)
		case <-time.After(5 * time.Second):
		}
		return ctx.Err()
	})

	if !cancelled.Load() || f.rows()[0].Status != jobs.Running {
		t.Errorf("cancelled %v, rows %+v", cancelled.Load(), f.rows())
	}
}

func TestJobs_ScheduleSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	runs := 0
	k := kind("k", func(context.Context, []byte) error { runs++; return nil })
	k.Every = time.Hour

	f.tick(f.runner("first", k)) // due as soon as it is added
	f.clock.advance(59 * time.Minute)
	restarted := f.runner("second", k)
	f.tick(restarted)
	early := runs
	f.clock.advance(time.Minute)
	f.tick(restarted)

	schedules, err := restarted.Schedules(t.Context())
	if early != 1 || runs != 2 || err != nil || len(schedules) != 1 {
		t.Fatalf("early %d, runs %d, schedules %+v %v", early, runs, schedules, err)
	}
	got := schedules[0]
	if got.Kind != "k" || got.LastRun == nil || !got.LastRun.Equal(f.clock.now()) ||
		!got.NextRun.Equal(f.clock.now().Add(time.Hour)) || got.LastStatus != jobs.Done || got.LastError != "" {
		t.Errorf("schedule = %+v", got)
	}
	if unscheduled, err := f.runner("third", kind("other", succeed)).Schedules(t.Context()); err != nil || len(unscheduled) != 0 {
		t.Errorf("schedules of kinds no longer registered = %+v %v", unscheduled, err)
	}
}

func TestJobs_StartTicksAndStopLetsJobsFinishThenCancels(t *testing.T) {
	f := newFixture(t)
	started := make(chan string, 2)
	finish := make(chan struct{})
	quick := kind("quick", func(context.Context, []byte) error { started <- "quick"; <-finish; return nil })
	stuck := kind("stuck", func(ctx context.Context, _ []byte) error { started <- "stuck"; <-ctx.Done(); return ctx.Err() })
	r, err := jobs.New(jobs.Config{
		Store: f.store, Kinds: []jobs.Kind{quick, stuck}, Owner: "a",
		Poll: 10 * time.Millisecond, Grace: 500 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.enqueue(r, "quick", "", "")
	f.enqueue(r, "stuck", "", "")
	for range 2 {
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatal("the jobs did not start")
		}
	}
	time.AfterFunc(50*time.Millisecond, func() { close(finish) })

	if err := r.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	rows := f.rows()
	// Interrupted by the shutdown: queued again, and no attempt used.
	if rows[0].Status != jobs.Done || rows[1].Status != jobs.Queued || rows[1].Attempts != 0 {
		t.Errorf("rows = %+v", rows)
	}
}

func TestJobs_KindsAreValidated(t *testing.T) {
	good := kind("k", succeed)
	for name, kinds := range map[string][]jobs.Kind{
		"no name":      {kind("", succeed)},
		"no function":  {kind("k", nil)},
		"twice":        {good, good},
		"no timeout":   {{Name: "k", Run: succeed, MaxAttempts: 1, Concurrency: 1}},
		"no attempts":  {{Name: "k", Run: succeed, Timeout: time.Second, Concurrency: 1}},
		"no room":      {{Name: "k", Run: succeed, Timeout: time.Second, MaxAttempts: 1}},
		"every second": {{Name: "k", Run: succeed, Timeout: time.Second, MaxAttempts: 1, Concurrency: 1, Every: -1}},
	} {
		if _, err := jobs.New(jobs.Config{Kinds: kinds}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
