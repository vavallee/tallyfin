package jobs_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/vavallee/tallyfin/internal/jobs"
)

func TestFanOut_CapsConcurrencyAndSpacesStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var running, most int
		var starts []time.Duration
		begin := time.Now()

		err := jobs.FanOut(t.Context(), jobs.Pace{Concurrency: 2, Interval: time.Second, Budget: time.Hour},
			[]int{1, 2, 3, 4}, func(context.Context, int) error {
				mu.Lock()
				running++
				most = max(most, running)
				starts = append(starts, time.Since(begin))
				mu.Unlock()
				time.Sleep(10 * time.Second)
				mu.Lock()
				running--
				mu.Unlock()
				return nil
			})

		want := []time.Duration{0, time.Second, 10 * time.Second, 11 * time.Second}
		if err != nil || most != 2 || len(starts) != 4 {
			t.Fatalf("%v, %d at once, starts %v", err, most, starts)
		}
		for i := range want {
			if starts[i] != want[i] {
				t.Errorf("starts %v, want %v", starts, want)
			}
		}
	})
}

// The budget is the run's deadline, so an upstream hold that outlasts it is
// refused at once rather than waited out (B27).
func TestFanOut_BudgetStopsNewWorkAndBoundsTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := 0

		err := jobs.FanOut(t.Context(), jobs.Pace{Concurrency: 1, Budget: time.Minute}, []int{1, 2, 3},
			func(ctx context.Context, _ int) error {
				started++
				if _, bounded := ctx.Deadline(); !bounded {
					t.Error("no deadline")
				}
				time.Sleep(2 * time.Minute)
				return nil
			})

		if started != 1 || err == nil || !strings.Contains(err.Error(), "2 of 3") {
			t.Errorf("%d started: %v", started, err)
		}
	})
}

func TestFanOut_OneFailureDoesNotStopTheOthers(t *testing.T) {
	bad := errors.New("bad one")
	var mu sync.Mutex
	done := 0

	err := jobs.FanOut(t.Context(), jobs.Pace{Concurrency: 3, Budget: time.Minute}, []int{1, 2, 3},
		func(_ context.Context, n int) error {
			switch n {
			case 1:
				return bad
			case 2:
				panic("boom")
			}
			mu.Lock()
			defer mu.Unlock()
			done++
			return nil
		})

	if done != 1 || !errors.Is(err, bad) || !strings.Contains(err.Error(), "boom") {
		t.Errorf("%d done: %v", done, err)
	}
}
