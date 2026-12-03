package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/jobs"
)

// Jobs stores the queue and the schedules.
type Jobs struct{ pool *pgxpool.Pool }

var _ jobs.Store = (*Jobs)(nil)

// NewJobs returns the store.
func NewJobs(pool *pgxpool.Pool) *Jobs { return &Jobs{pool} }

// Enqueue implements jobs.Store.
func (j *Jobs) Enqueue(context.Context, jobs.NewJob) (bool, error) { return false, nil }

// Claim implements jobs.Store.
func (j *Jobs) Claim(context.Context, string, string, time.Time, time.Time) (jobs.Job, bool, error) {
	return jobs.Job{}, false, nil
}

// Extend implements jobs.Store.
func (j *Jobs) Extend(context.Context, int64, string, time.Time) (bool, error) { return false, nil }

// Finish implements jobs.Store.
func (j *Jobs) Finish(context.Context, int64, string, jobs.Result) error { return nil }

// Reap implements jobs.Store.
func (j *Jobs) Reap(context.Context, time.Time) (int64, error) { return 0, nil }

// AddSchedule implements jobs.Store.
func (j *Jobs) AddSchedule(context.Context, string, time.Time) error { return nil }

// Fire implements jobs.Store.
func (j *Jobs) Fire(context.Context, jobs.NewJob, time.Time, time.Time) error { return nil }

// Schedules implements jobs.Store.
func (j *Jobs) Schedules(context.Context) ([]jobs.ScheduleStatus, error) { return nil, nil }
