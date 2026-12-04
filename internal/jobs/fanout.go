package jobs

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Pace spreads the work of a bulk run (B6, B27).
type Pace struct {
	Concurrency int           // items at once
	Interval    time.Duration // at least this between two starts
	// Budget is how long the run may take. It is the context's deadline, so a
	// shared upstream hold that would outlast it is refused at once.
	Budget time.Duration
}

// FanOut runs every item under the pace. A failure or panic of one does not
// stop the others; once the budget is spent no further item starts. The error
// joins every failure.
func FanOut[T any](ctx context.Context, pace Pace, items []T, run func(context.Context, T) error) error {
	ctx, cancel := context.WithTimeout(ctx, pace.Budget)
	defer cancel()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		failures []error
	)
	slots := make(chan struct{}, max(pace.Concurrency, 1))
	started := 0
	for _, item := range items {
		if !turn(ctx, slots, pace.Interval, started > 0) {
			break
		}
		started++
		wg.Go(func() {
			defer func() { <-slots }()
			if err := guard(ctx, item, run); err != nil {
				mu.Lock()
				defer mu.Unlock()
				failures = append(failures, err)
			}
		})
	}
	wg.Wait()
	if left := len(items) - started; left > 0 {
		failures = append(failures, fmt.Errorf("%d of %d not started: %w", left, len(items), context.Cause(ctx)))
	}
	return errors.Join(failures...)
}

// turn waits for the interval and a free slot, and reports false when the
// context ends first.
func turn(ctx context.Context, slots chan<- struct{}, interval time.Duration, spaced bool) bool {
	if spaced {
		select {
		case <-ctx.Done():
		case <-time.After(interval):
		}
	}
	if ctx.Err() != nil {
		return false
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	return ctx.Err() == nil
}

func guard[T any](ctx context.Context, item T, run func(context.Context, T) error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return run(ctx, item)
}
