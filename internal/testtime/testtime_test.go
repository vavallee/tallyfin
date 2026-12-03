package testtime

import (
	"sync"
	"testing"
	"time"
)

func TestFixed(t *testing.T) {
	t.Parallel()
	clock := Fixed(Reference)
	if !clock().Equal(Reference) {
		t.Fatalf("Fixed() = %v, want %v", clock(), Reference)
	}
	if !clock().Equal(clock()) {
		t.Fatal("Fixed() is not fixed")
	}
	local := time.Date(2026, 3, 14, 15, 9, 26, 0, time.FixedZone("X", 3600))
	if got := Fixed(local)(); got.Location() != time.UTC {
		t.Fatalf("Fixed() did not normalise to UTC: %v", got.Location())
	}
}

func TestStepper(t *testing.T) {
	t.Parallel()
	s := NewStepper(Reference)
	if !s.Now().Equal(Reference) {
		t.Fatal("first read is not the start value")
	}
	s.Advance(30 * time.Second)
	if !s.Now().Equal(Reference.Add(30 * time.Second)) {
		t.Fatal("Advance did not move the clock")
	}
	s.Advance(-10 * time.Second)
	if !s.Now().Equal(Reference.Add(20 * time.Second)) {
		t.Fatal("negative Advance did not move the clock back")
	}
	s.Set(Reference)
	if !s.Peek().Equal(Reference) {
		t.Fatal("Set did not move the clock")
	}
}

func TestStepperDefaultsToReference(t *testing.T) {
	t.Parallel()
	if !NewStepper(time.Time{}).Peek().Equal(Reference) {
		t.Fatal("zero start did not default to Reference")
	}
}

func TestStepperAutoStep(t *testing.T) {
	t.Parallel()
	s := NewStepper(Reference).AutoStep(10 * time.Second)
	for i := range 3 {
		want := Reference.Add(time.Duration(i) * 10 * time.Second)
		if got := s.Now(); !got.Equal(want) {
			t.Fatalf("read %d = %v, want %v", i, got, want)
		}
	}
	// Peek must not perturb the sequence.
	before := s.Peek()
	if !s.Peek().Equal(before) {
		t.Fatal("Peek advanced an auto-stepping clock")
	}
}

// TestStepperIsRaceFree exercises the mutex; it only means anything under -race.
func TestStepperIsRaceFree(t *testing.T) {
	t.Parallel()
	s := NewStepper(Reference).AutoStep(time.Millisecond)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_ = s.Now()
				s.Advance(time.Millisecond)
				_ = s.Peek()
			}
		}()
	}
	wg.Wait()
}
