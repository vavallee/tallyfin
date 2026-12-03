// Package jobs runs background work from a table, so that it survives a
// restart (docs/ARCHITECTURE.md 6.1).
package jobs

import (
	"context"
	"log/slog"
	"time"
)

// Job statuses.
const (
	Queued  = "queued"
	Running = "running"
	Done    = "done"
	Failed  = "failed" // out of attempts
	Dead    = "dead"   // its lease ran out with no attempts left
)

// Kind is one sort of job and how it is run.
type Kind struct {
	Name        string
	Every       time.Duration // how often it is scheduled; zero is on demand only
	Timeout     time.Duration
	MaxAttempts int
	Backoff     time.Duration // before the second attempt, doubled each time after
	Concurrency int           // of this kind in this process
	Run         func(ctx context.Context, payload []byte) error
}

// NewJob is a job to queue.
type NewJob struct {
	Kind        string
	DedupeKey   string // while one with this key is queued or running, no other is queued
	Payload     []byte // JSON; never a secret
	MaxAttempts int
	RunAfter    time.Time
}

// Job is a claimed job.
type Job struct {
	ID       int64
	Kind     string
	Payload  []byte
	Attempts int // finished without success
}

// Result is how a run ended.
type Result struct {
	Status   string // Done, Queued to try again, or Failed
	Error    string // redacted
	Attempts int
	RunAfter time.Time
}

// ScheduleStatus is a scheduled kind and how its last job went.
type ScheduleStatus struct {
	Kind       string
	LastRun    *time.Time
	NextRun    time.Time
	LastStatus string
	LastError  string
}

// Store keeps the queue and the schedules.
type Store interface {
	// Enqueue reports false when the dedupe key is already queued or running.
	Enqueue(ctx context.Context, job NewJob) (bool, error)
	// Claim takes the oldest due job of the kind, if any.
	Claim(ctx context.Context, kind, owner string, now, leaseUntil time.Time) (Job, bool, error)
	// Extend reports false when the owner no longer holds the job.
	Extend(ctx context.Context, id int64, owner string, leaseUntil time.Time) (bool, error)
	// Finish does nothing when the owner no longer holds the job.
	Finish(ctx context.Context, id int64, owner string, result Result) error
	// Reap gives up the leases that have run out, counting an attempt.
	Reap(ctx context.Context, now time.Time) (int64, error)
	// AddSchedule adds a schedule due at next, unless the kind has one.
	AddSchedule(ctx context.Context, kind string, next time.Time) error
	// Fire queues the job of a due schedule and sets when it is next due, as
	// one change.
	Fire(ctx context.Context, job NewJob, now, next time.Time) error
	Schedules(ctx context.Context) ([]ScheduleStatus, error)
}

// Config is what a Runner is built from.
type Config struct {
	Store  Store
	Kinds  []Kind
	Logger *slog.Logger
	Now    func() time.Time // time.Now when nil
	Owner  string           // names this process on its leases; random when empty
	Lease  time.Duration    // a minute when zero
	Poll   time.Duration    // how often to look for work; five seconds when zero
	// Grace is how long Stop lets running jobs finish before cancelling them.
	Grace time.Duration
}

// Runner runs the jobs of the registered kinds.
type Runner struct{}

// New returns a Runner.
func New(cfg Config) (*Runner, error) { return &Runner{}, nil }

// Prepare records the schedules of the kinds.
func (r *Runner) Prepare(ctx context.Context) error { return nil }

// Tick reaps, queues what is scheduled and starts what is due.
func (r *Runner) Tick(ctx context.Context) error { return nil }

// Wait returns when no job is running.
func (r *Runner) Wait() {}

// Enqueue queues a job of a registered kind.
func (r *Runner) Enqueue(ctx context.Context, kind, dedupeKey string, payload []byte) (bool, error) {
	return false, nil
}

// Start prepares the schedules and begins ticking.
func (r *Runner) Start(ctx context.Context) error { return nil }

// Stop ends ticking and waits for the running jobs.
func (r *Runner) Stop(ctx context.Context) error { return nil }

// Schedules lists the registered scheduled kinds.
func (r *Runner) Schedules(ctx context.Context) ([]ScheduleStatus, error) { return nil, nil }
