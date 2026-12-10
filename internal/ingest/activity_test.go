package ingest_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/live"
)

// listening is a subscription to everything the rig's service announces.
func listening(t *testing.T) (*live.Broker, *live.Subscription) {
	t.Helper()
	broker := live.New(1024, 1024)
	s := broker.Subscribe(func(live.Event) bool { return true }, nil)
	t.Cleanup(s.Close)
	return broker, s
}

// announced is what has been announced so far, as "type play".
func announced(s *live.Subscription) []string {
	var out []string
	for {
		select {
		case e := <-s.Events():
			out = append(out, e.Type+" "+e.Play)
		default:
			return out
		}
	}
}

func count(events []string, prefix string) (n int) {
	for _, e := range events {
		if len(e) >= len(prefix) && e[:len(prefix)] == prefix {
			n++
		}
	}
	return n
}

func TestActivity_ListsOpenPlaysWithWhatWasStoredOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a", "b")
		r.pushing(time.Minute)

		got := r.service.Activity()

		if len(got) != 2 || got[0].Server != 1 || got[0].Play.ItemID != "a" || got[0].Description.Title != "Item a" ||
			got[1].Description.Title != "Item b" || got[0].Play.StartedAt.After(got[1].Play.StartedAt) {
			t.Errorf("%+v", got)
		}
		r.remote.play("a")
		r.pushing(10 * time.Second)
		if got := r.service.Activity(); len(got) != 1 || got[0].Play.ItemID != "a" {
			t.Errorf("after one stopped: %+v", got)
		}
	})
}

// What was stored once about a play is needed again after a restart.
func TestActivity_SurvivesARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(time.Minute)
		first := r.service.Activity()

		again := &rig{remote: r.remote, store: r.store, servers: r.servers, excluder: r.excluder}
		again.run(t, nil)
		again.pushing(time.Minute)

		got := again.service.Activity()
		if len(first) != 1 || len(got) != 1 || got[0].Description.Title != "Item a" || got[0].Play.ID != first[0].Play.ID {
			t.Errorf("before %+v, after %+v", first, got)
		}
	})
}

func TestEvents_OpeningUpdatingAndClosingAreAnnounced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker, events := listening(t)
		r := start(t, func(c *ingest.Config) { c.Broker = broker })
		r.remote.play("a")
		r.pushing(time.Minute)
		r.remote.play()
		r.pushing(10 * time.Second)

		got := announced(events)

		if count(got, "play.opened ") != 1 || count(got, "play.updated ") < 1 || count(got, "play.closed ") != 1 ||
			!strings.HasPrefix(got[0], "play.opened ") || !strings.HasPrefix(got[len(got)-1], "play.closed ") {
			t.Errorf("%v", got)
		}
	})
}

func TestEvents_CarryTheActivityAndWhoseItIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker := live.New(64, 64)
		s := broker.Subscribe(func(live.Event) bool { return true }, nil)
		defer s.Close()
		r := start(t, func(c *ingest.Config) { c.Broker = broker })
		r.remote.play("a")
		r.pushing(10 * time.Second)

		e := <-s.Events()
		item, ok := e.Data.(ingest.Activity)

		if !ok || e.Server != 1 || e.User != "user-a" || e.Play != item.Play.ID || item.Description.Title != "Item a" {
			t.Errorf("%+v", e)
		}
	})
}

// S §3.13: the activity refresh interval is a debounce, not a poll.
func TestEvents_UpdatesAreDebouncedToTheRefreshInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker, events := listening(t)
		r := start(t, func(c *ingest.Config) {
			c.Broker = broker
			c.Refresh = func(context.Context) time.Duration { return 20 * time.Second }
		})
		r.remote.play("a")

		r.pushing(2 * time.Minute)

		updates := count(announced(events), "play.updated ")
		if updates < 4 || updates > 7 {
			t.Errorf("%d updates in 2 minutes at one per 20 s", updates)
		}
	})
}

// A change of stream is not held back by the debounce.
func TestEvents_AChangeOfStreamIsAnnouncedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker, events := listening(t)
		r := start(t, func(c *ingest.Config) {
			c.Broker = broker
			c.Refresh = func(context.Context) time.Duration { return time.Hour }
		})
		r.remote.play("a")
		r.pushing(30 * time.Second)
		announced(events)

		r.remote.method("Transcode")
		pass(5 * time.Second)
		r.remote.push()
		synctest.Wait()

		if got := announced(events); count(got, "play.updated ") != 1 {
			t.Errorf("%v", got)
		}
	})
}

func playing(t *testing.T, r *rig) string {
	t.Helper()
	got := r.service.Activity()
	if len(got) != 1 {
		t.Fatalf("%d open plays", len(got))
	}
	return got[0].Play.ID
}

func TestStop_AsksTheClientAndSaysRequested(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker, events := listening(t)
		r := start(t, func(c *ingest.Config) { c.Broker = broker })
		r.remote.play("a")
		r.pushing(30 * time.Second)
		id := playing(t, r)
		announced(events)

		err := r.service.Stop(t.Context(), id, "Time for bed")
		synctest.Wait()

		r.remote.mu.Lock()
		stops, messages := slices.Clone(r.remote.stops), slices.Clone(r.remote.messages)
		r.remote.mu.Unlock()
		got := announced(events)
		if err != nil || !slices.Equal(stops, []string{sessionID("a")}) || len(messages) != 1 ||
			count(got, "play.stop_requested "+id) != 1 || r.service.Activity()[0].StopRequested.IsZero() {
			t.Errorf("err %v, stops %v, messages %v, events %v", err, stops, messages, got)
		}
	})
}

// S §3.2: Jellyfin answers 204 whether or not the client obeys.
func TestStop_204FromJellyfinReportedAsRequestedNotStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker, events := listening(t)
		r := start(t, func(c *ingest.Config) { c.Broker = broker })
		r.remote.play("a") // and keeps playing
		r.pushing(30 * time.Second)
		id := playing(t, r)
		announced(events)

		if err := r.service.Stop(t.Context(), id, ""); err != nil {
			t.Fatal(err)
		}
		r.pushing(time.Minute)

		got := announced(events)
		if count(got, "play.stop_requested ") != 1 || count(got, "play.stop_ignored "+id) != 1 || count(got, "play.closed ") != 0 {
			t.Errorf("%v", got)
		}
		r.expectOpen(t, "the play goes on", 1)
	})
}

func TestStop_AClientThatStopsIsNotReportedIgnoring(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker, events := listening(t)
		r := start(t, func(c *ingest.Config) { c.Broker = broker })
		r.remote.honourStop = true
		r.remote.play("a")
		r.pushing(30 * time.Second)
		id := playing(t, r)

		if err := r.service.Stop(t.Context(), id, ""); err != nil {
			t.Fatal(err)
		}
		r.pushing(time.Minute)

		got := announced(events)
		if count(got, "play.stop_ignored ") != 0 || count(got, "play.closed "+id) != 1 {
			t.Errorf("%v", got)
		}
	})
}

func TestStop_RefusesWhatIsNotPlayingAndWhatCannotBeAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(30 * time.Second)
		id := playing(t, r)

		unknown := r.service.Stop(t.Context(), "no-such-play", "")
		r.remote.mu.Lock()
		r.remote.stopErr = errors.New("unreachable")
		r.remote.mu.Unlock()
		failed := r.service.Stop(t.Context(), id, "")

		if !errors.Is(unknown, ingest.ErrNoPlay) || failed == nil || errors.Is(failed, ingest.ErrNoPlay) ||
			!r.service.Activity()[0].StopRequested.IsZero() {
			t.Errorf("unknown %v, failed %v", unknown, failed)
		}
	})
}

// L8: an administrator closes what is open; a play still going opens again.
func TestCloseOpen_ClosesAsAdminAndSaysHowMany(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broker, events := listening(t)
		r := start(t, func(c *ingest.Config) { c.Broker = broker })
		r.remote.play("a", "b")
		r.pushing(30 * time.Second)

		n, err := r.service.CloseOpen(t.Context(), 1)
		synctest.Wait()

		closed := r.store.ofKind(play.Closed)
		if err != nil || n != 2 || len(closed) != 2 || closed[0].EndReason != play.Admin || len(r.service.Activity()) != 0 ||
			count(announced(events), "play.closed ") != 2 {
			t.Errorf("n %d, err %v, closed %+v", n, err, closed)
		}
		if _, err := r.service.CloseOpen(t.Context(), 99); !errors.Is(err, ingest.ErrNotHeld) {
			t.Errorf("another server: %v", err)
		}
	})
}

// M1.12: the raw stream information of an open play is the document last seen
// of it, as it would be stored.
func TestActivity_CarriesTheLastDocumentOfEachPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t, nil)
		r.remote.play("a")
		r.pushing(time.Minute)

		got := r.service.Activity()

		if len(got) != 1 || got[0].Last.Source != "ws" || got[0].Last.Received.IsZero() || !strings.Contains(string(got[0].Last.Body), `"UserId"`) {
			t.Errorf("%+v", got)
		}
	})
}
