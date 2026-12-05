package play_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

var start = time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)

const ownDevice = "tallyfin-device"

// timeline drives Apply with inputs at offsets from start.
type timeline struct {
	t        *testing.T
	settings play.Settings
	state    play.State
	events   []play.Event
}

func newTimeline(t *testing.T) *timeline {
	t.Helper()
	settings := play.DefaultSettings()
	settings.OwnDeviceID = ownDevice
	settings.NewID = counter()
	return &timeline{t: t, settings: settings}
}

func counter() func() string {
	n := 0
	return func() string { n++; return "play-" + strconv.Itoa(n) }
}

// at applies in at offset and returns what changed.
func (tl *timeline) at(offset time.Duration, in play.Input) []play.Event {
	next, events := play.Apply(tl.state, in, start.Add(offset), tl.settings)
	tl.state = next
	tl.events = append(tl.events, events...)
	return events
}

// polled applies a polled snapshot of these sessions.
func (tl *timeline) polled(offset time.Duration, sessions ...play.Session) []play.Event {
	return tl.at(offset, play.Snapshot{Sessions: sessions})
}

// pushed applies a snapshot the websocket sent.
func (tl *timeline) pushed(offset time.Duration, sessions ...play.Session) []play.Event {
	return tl.at(offset, play.Snapshot{Sessions: sessions, Pushed: true})
}

func (tl *timeline) of(kind play.EventKind) (plays []play.Instance) {
	for _, e := range tl.events {
		if e.Kind == kind {
			plays = append(plays, e.Play)
		}
	}
	return plays
}

// ended fails unless exactly one play closed, for reason, at offset.
func (tl *timeline) ended(reason play.EndReason, offset time.Duration) play.Instance {
	tl.t.Helper()
	closed := tl.of(play.Closed)
	if len(closed) != 1 {
		tl.t.Fatalf("%d plays closed, want 1: %+v", len(closed), closed)
	}
	got := closed[0]
	if got.EndReason != reason || !got.StoppedAt.Equal(start.Add(offset)) {
		tl.t.Fatalf("closed as %q at %v, want %q at %v", got.EndReason, got.StoppedAt.Sub(start), reason, offset)
	}
	return got
}

func (tl *timeline) opened(want int) []play.Instance {
	tl.t.Helper()
	got := tl.of(play.Opened)
	if len(got) != want {
		tl.t.Fatalf("%d plays opened, want %d: %+v", len(got), want, got)
	}
	return got
}

const (
	feature = 100 * time.Minute
	song    = 3 * time.Minute
)

func movie(id string) *play.Item { return &play.Item{ID: id, Type: "Movie", Runtime: feature} }

// watching is a session of one user and device showing item at position, having
// checked in at checkIn after start.
func watching(item *play.Item, position, checkIn time.Duration) play.Session {
	return play.Session{
		ID: "session-1", UserID: "user-1", DeviceID: "device-1",
		Item: item, Position: position, CheckIn: start.Add(checkIn),
	}
}

func idle() play.Session {
	return play.Session{ID: "session-1", UserID: "user-1", DeviceID: "device-1"}
}

func paused(s play.Session) play.Session { s.Paused = true; return s }
