// Package jobs runs background work from a table, so that it survives a
// restart (docs/ARCHITECTURE.md 6.1).
package jobs

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/vavallee/tallyfin/internal/redact"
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

const (
	defaultLease = time.Minute
	defaultPoll  = 5 * time.Second
	defaultGrace = 5 * time.Second
	// recordTimeout bounds writing how a run ended, also during shutdown.
	recordTimeout = 5 * time.Second
	// heartbeats is how many times a lease is extended within its length.
	heartbeats = 3
)

// errLost is why a run is cancelled when another holds its job.
var errLost = errors.New("the lease on the job was lost")

// Runner runs the jobs of the registered kinds.
type Runner struct {
	cfg   Config
	kinds map[string]Kind

	// running is the context of every run; cancel ends them at shutdown.
	running context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu       sync.Mutex
	busy     map[string]int // runs by kind
	stopping bool
	stop     chan struct{}
	stopped  chan struct{} // closed when the ticking loop has returned
}

// New returns a Runner.
func New(cfg Config) (*Runner, error) {
	cfg.defaults()
	r := &Runner{cfg: cfg, kinds: map[string]Kind{}, busy: map[string]int{}}
	for _, k := range cfg.Kinds {
		if err := r.register(k); err != nil {
			return nil, err
		}
	}
	r.running, r.cancel = context.WithCancel(context.Background())
	return r, nil
}

func (c *Config) defaults() {
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	c.Owner = cmp.Or(c.Owner, rand.Text())
	c.Lease = cmp.Or(c.Lease, defaultLease)
	c.Poll = cmp.Or(c.Poll, defaultPoll)
	c.Grace = cmp.Or(c.Grace, defaultGrace)
}

func (r *Runner) register(k Kind) error {
	_, twice := r.kinds[k.Name]
	if k.Name == "" || k.Run == nil || twice || k.Timeout <= 0 || k.MaxAttempts < 1 || k.Concurrency < 1 || k.Every < 0 {
		return fmt.Errorf("job kind %q needs a unique name, a function, a timeout, attempts and concurrency", k.Name)
	}
	r.kinds[k.Name] = k
	return nil
}

// Prepare records the schedules of the kinds. A new schedule is due at once.
func (r *Runner) Prepare(ctx context.Context) error {
	for _, k := range r.cfg.Kinds {
		if k.Every == 0 {
			continue
		}
		if err := r.cfg.Store.AddSchedule(ctx, k.Name, r.cfg.Now()); err != nil {
			return err
		}
	}
	return nil
}

// Tick reaps, queues what is scheduled and starts what is due.
func (r *Runner) Tick(ctx context.Context) error {
	now := r.cfg.Now()
	if reaped, err := r.cfg.Store.Reap(ctx, now); err != nil {
		return err
	} else if reaped > 0 {
		r.cfg.Logger.Warn("jobs whose lease ran out were given up", "count", reaped)
	}
	for _, k := range r.cfg.Kinds {
		if err := r.tickKind(ctx, k, now); err != nil {
			return fmt.Errorf("job kind %s: %w", k.Name, err)
		}
	}
	return nil
}

func (r *Runner) tickKind(ctx context.Context, k Kind, now time.Time) error {
	if k.Every > 0 {
		job := NewJob{Kind: k.Name, DedupeKey: k.Name, MaxAttempts: k.MaxAttempts, RunAfter: now}
		if err := r.cfg.Store.Fire(ctx, job, now, now.Add(k.Every)); err != nil {
			return err
		}
	}
	for r.free(k) {
		job, found, err := r.cfg.Store.Claim(ctx, k.Name, r.cfg.Owner, now, now.Add(r.cfg.Lease))
		if err != nil || !found {
			return err
		}
		r.launch(k, job)
	}
	return nil
}

// free reports whether another run of the kind may start. Only Tick starts
// runs, so the answer holds until it does.
func (r *Runner) free(k Kind) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busy[k.Name] < k.Concurrency
}

func (r *Runner) launch(k Kind, job Job) {
	r.mu.Lock()
	r.busy[k.Name]++
	r.mu.Unlock()
	r.wg.Go(func() {
		defer func() {
			r.mu.Lock()
			r.busy[k.Name]--
			r.mu.Unlock()
		}()
		r.execute(k, job)
	})
}

// execute runs one job while keeping its lease, and records how it ended.
func (r *Runner) execute(k Kind, job Job) {
	ctx, cancel := context.WithCancelCause(r.running)
	defer cancel(nil)
	beating := make(chan struct{})
	go func() {
		defer close(beating)
		r.heartbeat(ctx, job.ID, cancel)
	}()
	timed, done := context.WithTimeout(ctx, k.Timeout)
	err := run(timed, k, job.Payload)
	done()
	lost := errors.Is(context.Cause(ctx), errLost)
	cancel(nil)
	<-beating
	if lost {
		r.cfg.Logger.Warn("job abandoned", "kind", k.Name, "job", job.ID, "error", errLost)
		return
	}
	r.record(k, job, err)
}

func (r *Runner) heartbeat(ctx context.Context, id int64, cancel context.CancelCauseFunc) {
	ticker := time.NewTicker(r.cfg.Lease / heartbeats)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		held, err := r.cfg.Store.Extend(ctx, id, r.cfg.Owner, r.cfg.Now().Add(r.cfg.Lease))
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			r.cfg.Logger.Warn("job lease not extended", "job", id, "error", err)
		case !held:
			cancel(errLost)
			return
		}
	}
}

// run calls the kind's function; a panic is a failure of the job, not of the
// process.
func run(ctx context.Context, k Kind, payload []byte) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return k.Run(ctx, payload)
}

func (r *Runner) record(k Kind, job Job, err error) {
	now := r.cfg.Now()
	result := Result{Status: Done, Attempts: job.Attempts, RunAfter: now}
	switch {
	case err == nil:
	case r.interrupted():
		result.Status = Queued // not the job's failure, so no attempt is used
	default:
		result.Attempts++
		result.Error = redact.String(err.Error())
		result.Status = Failed
		if result.Attempts < k.MaxAttempts {
			result.Status, result.RunAfter = Queued, now.Add(k.Backoff<<(result.Attempts-1))
		}
		r.cfg.Logger.Warn("job failed", "kind", k.Name, "job", job.ID, "attempt", result.Attempts, "error", result.Error)
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordTimeout)
	defer cancel()
	if err := r.cfg.Store.Finish(ctx, job.ID, r.cfg.Owner, result); err != nil {
		// The lease will run out and the job be given up.
		r.cfg.Logger.Error("job result not recorded", "kind", k.Name, "job", job.ID, "error", err)
	}
}

func (r *Runner) interrupted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stopping && r.running.Err() != nil
}

// Wait returns when no job is running.
func (r *Runner) Wait() { r.wg.Wait() }

// Enqueue queues a job of a registered kind.
func (r *Runner) Enqueue(ctx context.Context, kind, dedupeKey string, payload []byte) (bool, error) {
	k, known := r.kinds[kind]
	if !known {
		return false, fmt.Errorf("job kind %q is not registered", kind)
	}
	return r.cfg.Store.Enqueue(ctx, NewJob{
		Kind: kind, DedupeKey: dedupeKey, Payload: payload, MaxAttempts: k.MaxAttempts, RunAfter: r.cfg.Now(),
	})
}

// Start prepares the schedules and begins ticking.
func (r *Runner) Start(ctx context.Context) error {
	if err := r.Prepare(ctx); err != nil {
		return err
	}
	r.stop, r.stopped = make(chan struct{}), make(chan struct{})
	go r.loop()
	return nil
}

func (r *Runner) loop() {
	defer close(r.stopped)
	ticker := time.NewTicker(r.cfg.Poll)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(r.running, r.cfg.Lease)
		if err := r.Tick(ctx); err != nil {
			r.cfg.Logger.Error("job tick failed", "error", err)
		}
		cancel()
		select {
		case <-r.stop:
			return
		case <-ticker.C:
		}
	}
}

// Stop ends ticking, gives running jobs Grace to finish, then cancels them. A
// cancelled job is queued again.
func (r *Runner) Stop(ctx context.Context) error {
	r.mu.Lock()
	r.stopping = true
	r.mu.Unlock()
	close(r.stop)
	<-r.stopped
	idle := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(idle)
	}()
	select {
	case <-idle:
		return nil
	case <-time.After(r.cfg.Grace):
	case <-ctx.Done():
	}
	r.cancel()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("jobs still running: %w", ctx.Err())
	}
}

// Schedules lists the registered scheduled kinds.
func (r *Runner) Schedules(ctx context.Context) ([]ScheduleStatus, error) {
	all, err := r.cfg.Store.Schedules(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(s ScheduleStatus) bool { return r.kinds[s.Kind].Every == 0 }), nil
}
