package live_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/live"
)

func everyone(live.Event) bool { return true }

func ofUser(user string) live.Filter { return func(e live.Event) bool { return e.User == user } }

func event(user, kind string) live.Event {
	return live.Event{Type: kind, Server: 1, User: user, Play: "p-" + user, Data: kind}
}

// got reads n events, or what arrives within a second.
func got(t *testing.T, s *live.Subscription, n int) []live.Event {
	t.Helper()
	var out []live.Event
	for len(out) < n {
		select {
		case e, ok := <-s.Events():
			if !ok {
				return out
			}
			out = append(out, e)
		case <-time.After(time.Second):
			t.Fatalf("%d of %d events: %+v", len(out), n, out)
		}
	}
	return out
}

func quiet(t *testing.T, s *live.Subscription) {
	t.Helper()
	select {
	case e := <-s.Events():
		t.Errorf("an event arrived: %+v", e)
	case <-time.After(30 * time.Millisecond):
	}
}

func TestBroker_DeliversInOrderToEverySubscriber(t *testing.T) {
	b := live.New(16, 16)
	one, two := b.Subscribe(everyone, nil), b.Subscribe(everyone, nil)
	defer one.Close()
	defer two.Close()

	first, second := b.Publish(event("a", "x")), b.Publish(event("a", "y"))

	for _, s := range []*live.Subscription{one, two} {
		events := got(t, s, 2)
		if events[0].Type != "x" || events[1].Type != "y" || events[0].Position != first || events[1].Position != second ||
			second.Seq != first.Seq+1 || first.Epoch != second.Epoch {
			t.Errorf("%+v %v %v", events, first, second)
		}
	}
}

func TestBroker_FilterDecidesPerEvent(t *testing.T) {
	b := live.New(16, 16)
	s := b.Subscribe(ofUser("a"), nil)
	defer s.Close()

	b.Publish(event("b", "not for a"))
	b.Publish(event("a", "for a"))
	b.Publish(event("", "for no one"))

	events := got(t, s, 1)
	if events[0].Type != "for a" {
		t.Errorf("%+v", events)
	}
	quiet(t, s)
}

// A change of what a subscriber may see applies to the next event.
func TestBroker_FilterCanChangeWhileSubscribed(t *testing.T) {
	b := live.New(16, 16)
	s := b.Subscribe(ofUser("a"), nil)
	defer s.Close()
	b.Publish(event("a", "before"))
	got(t, s, 1)

	s.SetFilter(ofUser("b"))
	b.Publish(event("a", "after, for a"))
	b.Publish(event("b", "after, for b"))

	if events := got(t, s, 1); events[0].Type != "after, for b" || s.Allowed(event("a", "")) || !s.Allowed(event("b", "")) {
		t.Errorf("%+v", events)
	}
	quiet(t, s)
}

func TestBroker_ResumeReplaysWhatWasMissedThatThePrincipalMaySee(t *testing.T) {
	b := live.New(16, 16)
	seen := b.Publish(event("a", "1"))
	b.Publish(event("b", "2, someone else's"))
	b.Publish(event("a", "3"))

	s := b.Subscribe(ofUser("a"), &seen)
	defer s.Close()
	b.Publish(event("a", "4"))

	events := got(t, s, 2)
	if events[0].Type != "3" || events[1].Type != "4" {
		t.Errorf("%+v", events)
	}
	quiet(t, s)
}

func TestBroker_ResumeFromTheLatestReplaysNothing(t *testing.T) {
	b := live.New(16, 16)
	latest := b.Publish(event("a", "1"))
	s := b.Subscribe(everyone, &latest)
	defer s.Close()

	quiet(t, s)
}

func TestBroker_ResumeBeyondWhatIsKeptAsksForResync(t *testing.T) {
	b := live.New(3, 16)
	old := b.Publish(event("a", "1"))
	for range 5 {
		b.Publish(event("a", "more"))
	}
	other := live.Position{Epoch: old.Epoch + 1, Seq: 1}
	future := live.Position{Epoch: old.Epoch, Seq: 99}

	for name, after := range map[string]live.Position{"too old": old, "another life": other, "from the future": future} {
		s := b.Subscribe(everyone, &after)
		events := got(t, s, 1)
		if events[0].Type != live.Resync {
			t.Errorf("%s: %+v", name, events)
		}
		quiet(t, s)
		s.Close()
	}
}

func TestBroker_SlowSubscriberIsEndedNotWaitedFor(t *testing.T) {
	b := live.New(16, 2)
	slow := b.Subscribe(everyone, nil)
	fast := b.Subscribe(everyone, nil)
	defer fast.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 10 {
			b.Publish(event("a", "x"))
			got(t, fast, 1)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a slow subscriber held up the publisher")
	}

	for range slow.Events() { // what it held, then the end
	}
	if !errors.Is(slow.Err(), live.ErrOverflow) {
		t.Errorf("err = %v", slow.Err())
	}
}

func TestBroker_CloseStopsDeliveryAndMayBeRepeated(t *testing.T) {
	b := live.New(16, 16)
	s := b.Subscribe(everyone, nil)

	s.Close()
	s.Close()
	b.Publish(event("a", "x"))

	if _, open := <-s.Events(); open || s.Err() != nil {
		t.Errorf("open %v, err %v", open, s.Err())
	}
}

func TestPosition_RoundTrips(t *testing.T) {
	p := live.Position{Epoch: 0xabc, Seq: 42}

	back, ok := live.ParsePosition(p.String())

	if !ok || back != p {
		t.Errorf("%q -> %v %v", p.String(), back, ok)
	}
	for _, bad := range []string{"", "1", "x-1", "1-x", "1-2-3", "-1", "1--2"} {
		if _, ok := live.ParsePosition(bad); ok {
			t.Errorf("%q was read", bad)
		}
	}
}

// ROADMAP M1.9: no data race with 100 subscribers (the legacy broker had one).
func TestBroker_NoRaceWithManySubscribers(t *testing.T) {
	b := live.New(64, 8)
	var readers, publishers sync.WaitGroup
	subscriptions := make([]*live.Subscription, 100)
	for i := range subscriptions {
		s := b.Subscribe(ofUser("a"), nil)
		subscriptions[i] = s
		readers.Go(func() {
			for range s.Events() {
				s.SetFilter(ofUser("a"))
				_ = s.Allowed(event("a", ""))
			}
		})
	}
	for range 4 {
		publishers.Go(func() {
			for range 200 {
				b.Publish(event("a", "x"))
			}
		})
	}
	for _, s := range subscriptions[:50] {
		go s.Close() // while events are still arriving
	}
	publishers.Wait()
	for _, s := range subscriptions {
		s.Close()
	}
	readers.Wait()
}
