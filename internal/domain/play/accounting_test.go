package play_test

import (
	"slices"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

const ms = time.Millisecond

// accounted fails unless p's time is divided as given.
func accounted(t *testing.T, p play.Instance, played, paused, unobserved time.Duration) {
	t.Helper()
	if p.PlayedFor != played || p.PausedFor != paused || p.UnobservedFor != unobserved {
		t.Errorf("played %v paused %v unobserved %v, want %v %v %v",
			p.PlayedFor, p.PausedFor, p.UnobservedFor, played, paused, unobserved)
	}
}

// only is the single play that closed.
func (tl *timeline) only() play.Instance {
	tl.t.Helper()
	closed := tl.of(play.Closed)
	if len(closed) != 1 {
		tl.t.Fatalf("%d plays closed, want 1: %+v", len(closed), closed)
	}
	return closed[0]
}

// watch plays item from position for a stretch of offset, checking in every 10 s,
// then stops.
func (tl *timeline) watch(item *play.Item, position, stretch time.Duration) play.Instance {
	tl.t.Helper()
	at := time.Duration(0)
	for ; at < stretch; at += 10 * s {
		tl.pushed(at, watching(item, position+at, at))
	}
	tl.pushed(stretch, watching(item, position+stretch, stretch))
	tl.pushed(stretch, idle())
	return tl.only()
}

func TestL10_DefaultMinimumsAndContinuation(t *testing.T) {
	got := play.DefaultSettings()

	if got.MinPlayVideo != 120*s || got.MinPlayTrack != 15*s || got.ContinuedSessionThreshold != 15*s {
		t.Errorf("%+v", got)
	}
}

func TestL6_AnIntervalIsCreditedByTheStateItBeganIn(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(10*s, paused(watching(movie("a"), 10*s, 10*s)))
	tl.pushed(25*s, watching(movie("a"), 10*s, 25*s))
	tl.pushed(30*s, idle())

	got := tl.only()
	accounted(t, got, 15*s, 15*s, 0)
}

func TestL6_PlayingCreditStopsAtTheCheckInGrace(t *testing.T) {
	tl := newTimeline(t)
	stuck := watching(movie("a"), 10*s, 0)

	tl.pushed(0, stuck)
	tl.pushed(50*s, stuck)
	tl.pushed(100*s, stuck)
	tl.pushed(110*s, watching(movie("a"), 20*s, 110*s))
	tl.pushed(115*s, idle())

	accounted(t, tl.only(), 65*s, 0, 50*s)
}

func TestL6_TimeAfterTheEndIsTakenBack(t *testing.T) {
	cases := map[string]play.Session{
		"stale":                          watching(movie("a"), 10*s, 0),
		"stopped after a silent pause":   paused(watching(movie("a"), 10*s, 0)),
		"stopped after a silent playing": watching(movie("a"), 10*s, 0),
	}
	for name, session := range cases {
		t.Run(name, func(t *testing.T) {
			tl := newTimeline(t)
			tl.pushed(0, session)
			tl.pushed(3*m, session)
			if name != "stale" {
				tl.pushed(4*m, idle())
			} else {
				tl.pushed(6*m, session)
			}

			got := tl.only()
			if !got.StoppedAt.Equal(start.Add(m)) {
				t.Fatalf("stopped at %v", got.StoppedAt.Sub(start))
			}
			if session.Paused {
				accounted(t, got, 0, m, 0)
			} else {
				accounted(t, got, m, 0, 0)
			}
		})
	}
}

func TestL6_AGapIsUnobserved(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(0, watching(movie("a"), 0, 0))
	tl.polled(30*s, watching(movie("a"), 30*s, 30*s))

	tl.polled(10*m, watching(movie("a"), 10*m, 10*m))
	tl.polled(10*m+20*s, idle())

	accounted(t, tl.only(), 50*s, 0, 10*m-30*s)
}

func TestL6_TheGapOfARejoinIsUnobserved(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(10*s, idle())
	tl.pushed(30*s, watching(movie("a"), 10*s, 30*s))
	tl.pushed(40*s, idle())

	closed := tl.of(play.Closed)
	accounted(t, closed[len(closed)-1], 20*s, 0, 20*s)
}

// Rounding each gap to a second would make these hundred intervals drift.
func TestL6_NothingIsRoundedPerInterval(t *testing.T) {
	tl := newTimeline(t)
	var at time.Duration
	for i := range 100 {
		at = time.Duration(i) * 1499 * ms
		tl.pushed(at+300*time.Microsecond, watching(movie("a"), at, at))
	}

	tl.pushed(at+300*time.Microsecond, idle())

	accounted(t, tl.only(), 99*1499*ms, 0, 0)
}

func TestL7_APauseShorterThanTheIntervalIsCountedOnce(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))

	tl.pushed(1*s, paused(watching(movie("a"), s, s)))
	tl.pushed(2*s, paused(watching(movie("a"), s, s)))
	tl.pushed(4*s, watching(movie("a"), s, 4*s))
	tl.pushed(5*s, idle())

	got := tl.only()
	accounted(t, got, 2*s, 3*s, 0)
	if got.PauseCount != 1 {
		t.Errorf("%d pauses", got.PauseCount)
	}
}

func TestL7_EachPauseCountsAndAPausedStartDoesNot(t *testing.T) {
	tl := newTimeline(t)
	for i, isPaused := range []bool{true, false, true, false, true} {
		at := time.Duration(i) * 5 * s
		session := watching(movie("a"), at, at)
		session.Paused = isPaused
		tl.pushed(at, session)
	}

	if got := tl.state.Open[0].PauseCount; got != 2 {
		t.Errorf("%d pauses", got)
	}
}

// The recorded stops of V3, through the rules rather than ServerWatched alone.
func TestL9_ServerModeThroughApplyPerVersion(t *testing.T) {
	for _, version := range []string{"10.11.11", "12.0.0", "12.4.0"} {
		compared := 0
		for _, c := range recordedCases(t, version) {
			if c.PlayedAfterStart {
				continue
			}
			compared++
			tl := newTimeline(t)
			tl.settings.Thresholds = thresholds(c)
			item := &play.Item{ID: "x", Type: c.Type, Runtime: time.Duration(c.RunTimeTicks) * tick}

			tl.pushed(0, watching(item, time.Duration(c.PlaybackPositionTicks)*tick, 0))
			tl.pushed(s, idle())

			if got := tl.only(); got.Watched != c.Played || got.Rule.Mode != play.ServerMode || got.Rule.Thresholds != thresholds(c) {
				t.Errorf("%s %+v: watched %v by %+v", version, c, got.Watched, got.Rule)
			}
		}
		if compared < 40 {
			t.Errorf("%s: %d compared", version, compared)
		}
	}
}

func TestL9_Table(t *testing.T) {
	track := &play.Item{ID: "x", Type: "Audio", Runtime: 200 * s}
	cases := []struct {
		name     string
		mode     play.WatchedMode
		item     *play.Item
		position time.Duration
		watched  bool
		percent  float64
	}{
		{"track under half, server", play.ServerMode, track, 99 * s, false, 49.5},
		{"track at half, server", play.ServerMode, track, 100 * s, true, 50},
		{"track under half, fixed", play.FixedMode, track, 99 * s, false, 49.5},
		{"track at half, fixed", play.FixedMode, track, 100 * s, true, 50},
		{"movie under 85, fixed", play.FixedMode, movie("a"), 84 * m, false, 84},
		{"movie at 85, fixed", play.FixedMode, movie("a"), 85 * m, true, 85},
		{"movie past the end", play.FixedMode, movie("a"), feature + m, true, 100},
		{"movie over 90, server", play.ServerMode, movie("a"), 91 * m, true, 91},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tl := newTimeline(t)
			tl.settings.WatchedMode = c.mode

			tl.pushed(0, watching(c.item, c.position, 0))
			tl.pushed(s, idle())

			got := tl.only()
			if got.Watched != c.watched || got.Percent == nil || *got.Percent != c.percent {
				t.Errorf("watched %v percent %v", got.Watched, got.Percent)
			}
		})
	}
}

func TestL9_TheRuleIsStoredWithThePlay(t *testing.T) {
	tl := newTimeline(t)
	tl.settings.WatchedMode, tl.settings.EpisodePercent = play.FixedMode, 70
	tl.pushed(0, watching(&play.Item{ID: "x", Type: "Episode", Runtime: feature}, 0, 0))

	tl.pushed(s, idle())

	want := play.WatchedRule{Mode: play.FixedMode, Percent: 70, EndSnap: 10 * s}
	if got := tl.only().Rule; got != want {
		t.Errorf("%+v", got)
	}
}

func TestL9_WhatHasNoPercentage(t *testing.T) {
	for name, item := range map[string]*play.Item{
		"zero runtime": {ID: "x", Type: "Movie"},
		"live TV":      {ID: "x", Type: "TvChannel", Runtime: m},
	} {
		tl := newTimeline(t)
		tl.pushed(0, watching(item, m, 0))

		tl.pushed(s, idle())

		if got := tl.only(); got.Watched || got.Percent != nil {
			t.Errorf("%s: watched %v percent %v", name, got.Watched, got.Percent)
		}
	}
}

// The position at the end decides, though on_watched fired on the way.
func TestL9_ReachingTheThresholdIsAnnouncedOnce(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 80*m, 0))
	tl.pushed(10*s, watching(movie("a"), 91*m, 10*s))
	tl.pushed(20*s, watching(movie("a"), 92*m, 20*s))
	tl.pushed(30*s, watching(movie("a"), 40*m, 30*s))
	tl.pushed(40*s, watching(movie("a"), 95*m, 40*s))
	tl.pushed(50*s, watching(movie("a"), 40*m, 50*s))
	tl.pushed(60*s, idle())

	if got := tl.of(play.Reached); len(got) != 1 || got[0].Position != 91*m {
		t.Errorf("%+v", got)
	}
	if tl.only().Watched {
		t.Error("watched, though it ended at 40 minutes")
	}
}

func TestL9_APlayThatOpensPastTheThresholdIsAnnounced(t *testing.T) {
	tl := newTimeline(t)

	events := tl.pushed(0, watching(movie("a"), 95*m, 0))

	if len(events) != 2 || events[0].Kind != play.Opened || events[1].Kind != play.Reached {
		t.Errorf("%+v", events)
	}
}

func TestL10_WhatCounts(t *testing.T) {
	track := &play.Item{ID: "x", Type: "Audio", Runtime: song}
	short := &play.Item{ID: "x", Type: "Audio", Runtime: 29 * s}
	cases := []struct {
		name    string
		item    *play.Item
		played  time.Duration
		counted bool
	}{
		{"14 s of a 3 minute track", track, 14 * s, false},
		{"15 s of a 3 minute track", track, 15 * s, true},
		{"a track under 30 s", short, s, true},
		{"a track of unknown length", &play.Item{ID: "x", Type: "Audio"}, 14 * s, false},
		{"119 s of a movie", movie("a"), 119 * s, false},
		{"120 s of a movie", movie("a"), 120 * s, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tl := newTimeline(t)

			got := tl.watch(c.item, 0, c.played)

			if got.Counted != c.counted || got.PlayedFor != c.played {
				t.Errorf("counted %v after %v", got.Counted, got.PlayedFor)
			}
		})
	}
}

// Pausing is not playing.
func TestL10_PausedTimeDoesNotCount(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, paused(watching(movie("a"), 0, 0)))
	tl.pushed(50*s, paused(watching(movie("a"), 0, 50*s)))
	tl.pushed(100*s, paused(watching(movie("a"), 0, 100*s)))

	tl.pushed(130*s, idle())

	if tl.only().Counted {
		t.Error("counted")
	}
}

func TestL14_InitialAndContinued(t *testing.T) {
	episode := func(id string) *play.Item { return &play.Item{ID: id, Type: "Episode", Runtime: feature} }
	cases := map[string]struct {
		after   time.Duration
		change  func(*play.Session)
		initial bool
	}{
		"at once":        {14 * s, func(*play.Session) {}, false},
		"after 15 s":     {15 * s, func(*play.Session) {}, true},
		"another device": {s, func(x *play.Session) { x.DeviceID = "device-2" }, true},
		"another user":   {s, func(x *play.Session) { x.UserID = "user-2" }, true},
		"another class":  {s, func(x *play.Session) { x.Item = movie("m") }, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tl := newTimeline(t)
			tl.pushed(0, watching(episode("e1"), 0, 0))
			tl.pushed(m, idle())
			next := watching(episode("e2"), 0, m+c.after)
			c.change(&next)

			tl.pushed(m+c.after, next)

			got := tl.opened(2)
			if !got[0].Initial || got[1].Initial != c.initial {
				t.Errorf("initial %v then %v", got[0].Initial, got[1].Initial)
			}
		})
	}
}

func TestL14_TheNextItemOfAQueueContinues(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))

	tl.pushed(m, watching(movie("b"), 0, m))

	if tl.opened(2)[1].Initial {
		t.Error("initial")
	}
}

func TestL17_AdditionalUsersAreParticipants(t *testing.T) {
	tl := newTimeline(t)
	together := watching(movie("a"), 0, 0)
	together.AdditionalUserIDs = []string{"user-2", "user-1"}
	tl.pushed(0, together)
	before := tl.state

	joined := watching(movie("a"), 10*s, 10*s)
	joined.AdditionalUserIDs = []string{"user-3"}
	tl.pushed(10*s, joined)
	tl.pushed(20*s, idle())

	got := tl.only()
	if got.UserID != "user-1" || !slices.Equal(got.Participants, []string{"user-2", "user-3"}) {
		t.Errorf("%s with %v", got.UserID, got.Participants)
	}
	if !slices.Equal(before.Open[0].Participants, []string{"user-2"}) {
		t.Errorf("the earlier state changed: %v", before.Open[0].Participants)
	}
	tl.opened(1)
}
