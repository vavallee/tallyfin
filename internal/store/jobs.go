package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/jobs"
)

// Jobs stores the queue and the schedules.
type Jobs struct{ pool *pgxpool.Pool }

var _ jobs.Store = (*Jobs)(nil)

// NewJobs returns the store.
func NewJobs(pool *pgxpool.Pool) *Jobs { return &Jobs{pool} }

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func enqueue(ctx context.Context, db execer, job jobs.NewJob) (bool, error) {
	payload := job.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	tag, err := db.Exec(ctx, `insert into job (kind, dedupe_key, payload, max_attempts, run_after)
		values ($1, nullif($2, ''), $3, $4, $5)
		on conflict (kind, dedupe_key) where status in ('queued', 'running') do nothing`,
		job.Kind, job.DedupeKey, string(payload), job.MaxAttempts, job.RunAfter)
	return tag.RowsAffected() == 1, err
}

// Enqueue implements jobs.Store.
func (j *Jobs) Enqueue(ctx context.Context, job jobs.NewJob) (bool, error) {
	return enqueue(ctx, j.pool, job)
}

// Claim implements jobs.Store. Rows another process is claiming are passed
// over rather than waited for.
func (j *Jobs) Claim(ctx context.Context, kind, owner string, now, leaseUntil time.Time) (jobs.Job, bool, error) {
	var job jobs.Job
	err := j.pool.QueryRow(ctx, `update job set status = 'running', lease_owner = $2, lease_until = $4
		where id = (select id from job where kind = $1 and status = 'queued' and run_after <= $3
			order by run_after, id for update skip locked limit 1)
		returning id, kind, payload, attempts`, kind, owner, now, leaseUntil).
		Scan(&job.ID, &job.Kind, &job.Payload, &job.Attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return jobs.Job{}, false, nil
	}
	return job, err == nil, err
}

// Extend implements jobs.Store.
func (j *Jobs) Extend(ctx context.Context, id int64, owner string, leaseUntil time.Time) (bool, error) {
	tag, err := j.pool.Exec(ctx, `update job set lease_until = $3
		where id = $1 and lease_owner = $2 and status = 'running'`, id, owner, leaseUntil)
	return tag.RowsAffected() == 1, err
}

// Finish implements jobs.Store.
func (j *Jobs) Finish(ctx context.Context, id int64, owner string, result jobs.Result) error {
	_, err := j.pool.Exec(ctx, `update job set status = $3, last_error = nullif($4, ''), attempts = $5, run_after = $6,
			lease_owner = null, lease_until = null
		where id = $1 and lease_owner = $2 and status = 'running'`,
		id, owner, result.Status, result.Error, result.Attempts, result.RunAfter)
	return err
}

// Reap implements jobs.Store.
func (j *Jobs) Reap(ctx context.Context, now time.Time) (int64, error) {
	tag, err := j.pool.Exec(ctx, `update job set attempts = attempts + 1,
			status = case when attempts + 1 >= max_attempts then 'dead' else 'queued' end,
			last_error = 'lease expired', run_after = $1, lease_owner = null, lease_until = null
		where status = 'running' and lease_until <= $1`, now)
	return tag.RowsAffected(), err
}

// AddSchedule implements jobs.Store.
func (j *Jobs) AddSchedule(ctx context.Context, kind string, next time.Time) error {
	_, err := j.pool.Exec(ctx, `insert into schedule (kind, next_run) values ($1, $2) on conflict (kind) do nothing`, kind, next)
	return err
}

// Fire implements jobs.Store.
func (j *Jobs) Fire(ctx context.Context, job jobs.NewJob, now, next time.Time) error {
	return pgx.BeginFunc(ctx, j.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update schedule set last_run = $2, next_run = $3 where kind = $1 and next_run <= $2`,
			job.Kind, now, next)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = enqueue(ctx, tx, job)
		return err
	})
}

// Schedules implements jobs.Store.
func (j *Jobs) Schedules(ctx context.Context) ([]jobs.ScheduleStatus, error) {
	rows, err := j.pool.Query(ctx, `select s.kind, s.last_run, s.next_run, coalesce(j.status, ''), coalesce(j.last_error, '')
		from schedule s left join lateral (
			select status, last_error from job where job.kind = s.kind order by id desc limit 1
		) j on true order by s.kind`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[jobs.ScheduleStatus])
}
