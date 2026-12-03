package store_test

import (
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

func TestJobs_QueueClaimExtendFinish(t *testing.T) {
	ctx := t.Context()
	queue := store.NewJobs(testdb.New(t))
	job := jobs.NewJob{Kind: "k", DedupeKey: "d", MaxAttempts: 2, RunAfter: created}

	first, firstErr := queue.Enqueue(ctx, job)
	second, secondErr := queue.Enqueue(ctx, job)
	_, early, earlyErr := queue.Claim(ctx, "k", "a", created.Add(-time.Second), created)
	claimed, found, claimErr := queue.Claim(ctx, "k", "a", created, created.Add(time.Minute))
	held, heldErr := queue.Extend(ctx, claimed.ID, "a", created.Add(2*time.Minute))
	other, otherErr := queue.Extend(ctx, claimed.ID, "b", created.Add(2*time.Minute))
	finishErr := queue.Finish(ctx, claimed.ID, "a", jobs.Result{Status: jobs.Done, RunAfter: created})
	after, afterErr := queue.Enqueue(ctx, job)

	if !first || second || firstErr != nil || secondErr != nil || early || earlyErr != nil {
		t.Errorf("queued %v %v, early claim %v: %v %v %v", first, second, early, firstErr, secondErr, earlyErr)
	}
	if !found || claimErr != nil || string(claimed.Payload) != "{}" || !held || heldErr != nil || other || otherErr != nil {
		t.Errorf("claimed %+v %v %v, held %v, other %v", claimed, found, claimErr, held, other)
	}
	if finishErr != nil || !after || afterErr != nil {
		t.Errorf("finish %v, queued again %v %v", finishErr, after, afterErr)
	}
}

func TestJobs_ScheduleFiresOnlyWhenDue(t *testing.T) {
	ctx := t.Context()
	queue := store.NewJobs(testdb.New(t))
	job := jobs.NewJob{Kind: "k", DedupeKey: "k", MaxAttempts: 1, RunAfter: created}
	if err := queue.AddSchedule(ctx, "k", created.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := queue.AddSchedule(ctx, "k", created); err != nil { // keeps the first
		t.Fatal(err)
	}

	earlyErr := queue.Fire(ctx, job, created, created.Add(time.Hour))
	before, _ := queue.Schedules(ctx)
	dueErr := queue.Fire(ctx, job, created.Add(time.Hour), created.Add(2*time.Hour))
	after, err := queue.Schedules(ctx)

	if earlyErr != nil || dueErr != nil || err != nil || len(before) != 1 || before[0].LastRun != nil || before[0].LastStatus != "" {
		t.Fatalf("before %+v, %v %v %v", before, earlyErr, dueErr, err)
	}
	if after[0].LastRun == nil || !after[0].NextRun.Equal(created.Add(2*time.Hour)) || after[0].LastStatus != jobs.Queued {
		t.Errorf("after %+v", after)
	}
}
