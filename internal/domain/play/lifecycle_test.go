package play_test

import (
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

const (
	s = time.Second
	m = time.Minute
)

func TestDefaultSettings_AreThoseOfTheScope(t *testing.T) {
	got := play.DefaultSettings()

	if got.ReconcileInterval != 60*s || got.CheckinGrace != 60*s || got.StaleCloseAfter != 5*m ||
		got.ServerDownCloseAfter != 15*m || got.ResumeTolerance != 60*s || got.RejoinWindow != 30*s ||
		got.EndSnap != 10*s {
		t.Errorf("durations: %+v", got)
	}
	if got.WatchedMode != play.ServerMode || got.MoviePercent != 85 || got.EpisodePercent != 85 ||
		got.OtherPercent != 85 || got.Thresholds.TrackPercent != 50 {
		t.Errorf("watched: %+v", got)
	}
	// Jellyfin's own defaults, until a server's are read.
	want := play.Thresholds{
		MinResumePct: 5, MaxResumePct: 90, MinResumeDuration: 5 * m,
		MinAudiobookResume: 5 * m, MaxAudiobookResume: 5 * m, TrackPercent: 50,
	}
	if got.Thresholds != want {
		t.Errorf("thresholds: %+v", got.Thresholds)
	}
}

func TestL3_APlayOpensWithWhatTheSnapshotShowed(t *testing.T) {
	tl := newTimeline(t)

	tl.polled(10*s, watching(movie("a"), 2*m, 9*s))

	got := tl.opened(1)[0]
	if got.ID == "" || got.SessionID != "session-1" || got.UserID != "user-1" || got.DeviceID != "device-1" ||
		got.ItemID != "a" || got.Class != play.Movie || got.Runtime != feature || got.StartPosition != 2*m ||
		got.Position != 2*m || !got.StartedAt.Equal(start.Add(10*s)) || got.EndReason != "" {
		t.Errorf("%+v", got)
	}
}

func TestL3_TwoEpisodesInOneSessionAreTwoPlays(t *testing.T) {
	tl := newTimeline(t)
	one := &play.Item{ID: "e1", Type: "Episode", Runtime: 20 * m}
	two := &play.Item{ID: "e2", Type: "Episode", Runtime: 20 * m}

	tl.pushed(0, watching(one, 0, 0))
	tl.pushed(19*m, watching(one, 19*m, 19*m))
	tl.pushed(20*m, watching(two, 0, 20*m))

	got := tl.opened(2)
	if got[0].ID == got[1].ID || got[1].ItemID != "e2" || got[1].Class != play.Episode {
		t.Errorf("%+v", got)
	}
	tl.ended(play.ItemChange, 20*m)
}

func TestL3_EachSessionHasItsOwnPlay(t *testing.T) {
	tl := newTimeline(t)
	other := watching(movie("a"), 0, 0)
	other.ID, other.UserID, other.DeviceID = "session-2", "user-2", "device-2"

	tl.polled(0, watching(movie("a"), 0, 0), other)
	tl.polled(5*s, watching(movie("a"), 5*s, 5*s), other)

	tl.opened(2)
	if len(tl.state.Open) != 2 {
		t.Errorf("open: %+v", tl.state.Open)
	}
}

func TestL4_ADifferentUserIsADifferentPlay(t *testing.T) {
	tl := newTimeline(t)
	next := watching(movie("a"), 10*s, 5*s)
	next.UserID = "user-2"

	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(5*s, next)

	tl.opened(2)
	tl.ended(play.ItemChange, 5*s)
}

// Another version of the file, or another track, leaves the item what it was.
func TestL4_TheSameItemIsTheSamePlay(t *testing.T) {
	tl := newTimeline(t)
	other := movie("a")
	other.Runtime = feature + s // an alternate version

	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(5*s, watching(other, 5*s, 5*s))

	tl.opened(1)
	if len(tl.of(play.Closed)) != 0 {
		t.Errorf("closed: %+v", tl.of(play.Closed))
	}
}

func TestL4_AChangeToSomethingNotRecordedEndsThePlay(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(5*s, watching(&play.Item{ID: "t", Type: "Trailer"}, 0, 5*s))

	tl.opened(1)
	tl.ended(play.ItemChange, 5*s)
}

func TestL5_ReturningToTheStartAfterWatchingIsANewPlay(t *testing.T) {
	for _, mode := range []play.WatchedMode{play.ServerMode, play.FixedMode} {
		tl := newTimeline(t)
		tl.settings.WatchedMode = mode

		tl.pushed(0, watching(movie("a"), 0, 0))
		tl.pushed(95*m, watching(movie("a"), 95*m, 95*m))
		tl.pushed(95*m+5*s, watching(movie("a"), 10*s, 95*m+5*s))

		got := tl.opened(2)
		first := tl.ended(play.Restart, 95*m+5*s)
		if !first.ReachedWatched || first.Position != 95*m || got[1].ReachedWatched || got[1].StartPosition != 10*s {
			t.Errorf("%s: %+v then %+v", mode, first, got[1])
		}
	}
}

func TestL5_SeekingBackBeforeWatchingIsTheSamePlay(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(50*m, watching(movie("a"), 50*m, 50*m))
	tl.pushed(50*m+5*s, watching(movie("a"), 10*s, 50*m+5*s))

	tl.opened(1)
}

// A position the server extrapolated is no evidence of watching.
func TestL5_OnlyCheckInsCountAsWatching(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(5*s, watching(movie("a"), 95*m, 0))
	tl.pushed(10*s, watching(movie("a"), 10*s, 10*s))

	tl.opened(1)
}

func TestL5_FixedModeFloorIsFivePercent(t *testing.T) {
	tl := newTimeline(t)
	tl.settings.WatchedMode = play.FixedMode
	tl.settings.Thresholds.MinResumePct = 50

	tl.pushed(0, watching(movie("a"), 95*m, 0))
	tl.pushed(5*s, watching(movie("a"), 6*m, 5*s))

	tl.opened(1)
}

func TestL8_ASessionWithNoItemHasStopped(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(30*s, idle())

	tl.ended(play.Stopped, 30*s)
	if len(tl.state.Open) != 0 {
		t.Errorf("open: %+v", tl.state.Open)
	}
}

func TestL8_AnOmittedSessionStoppedNoLaterThanItsLastCheckInAllows(t *testing.T) {
	tl := newTimeline(t)

	tl.polled(0, watching(movie("a"), 0, 0))
	tl.polled(60*s, watching(movie("a"), 10*s, 10*s)) // checked in, seen at 60 s
	tl.polled(120*s, watching(movie("a"), 10*s, 10*s))
	tl.polled(180 * s)

	tl.ended(play.Stopped, 120*s) // 60 s after the last check-in was seen
}

func TestL8_ServerRestartingClosesAtTheMessage(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.at(42*s, play.ServerRestarting{})

	tl.ended(play.ServerRestart, 42*s)
}

func TestL8_NoCheckInWhilePlayingGoesStale(t *testing.T) {
	tl := newTimeline(t)
	stuck := watching(movie("a"), 10*s, 0)

	for at := time.Duration(0); at <= 6*m; at += m {
		tl.polled(at, stuck)
	}

	tl.opened(1) // and the stuck session opens no second one
	tl.ended(play.Stale, 60*s)
}

func TestL8_APausedPlayNeverGoesStale(t *testing.T) {
	tl := newTimeline(t)

	for at := time.Duration(0); at <= 20*m; at += m {
		tl.polled(at, paused(watching(movie("a"), 10*s, 0)))
	}

	if len(tl.of(play.Closed)) != 0 {
		t.Errorf("closed: %+v", tl.of(play.Closed))
	}
}

func TestL8_AStaleSessionThatChecksInAgainStartsANewPlay(t *testing.T) {
	tl := newTimeline(t)
	for at := time.Duration(0); at <= 6*m; at += m {
		tl.polled(at, watching(movie("a"), 10*s, 0))
	}

	tl.polled(7*m, watching(movie("a"), 20*s, 7*m))

	tl.opened(2)
	if len(tl.state.Held) != 0 {
		t.Errorf("held: %+v", tl.state.Held)
	}
}

// C20, B24: not hearing from a server is not hearing that nothing plays.
func TestL8_AFailedPollAloneNeverCloses(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))

	tl.at(10*s, play.SocketLost{})
	for at := 60 * s; at < 15*m; at += m {
		tl.at(at, play.Unreachable{})
	}

	if len(tl.of(play.Closed)) != 0 || len(tl.state.Open) != 1 {
		t.Errorf("closed: %+v", tl.of(play.Closed))
	}
}

func TestL8_AServerDownLongEnoughClosesAtTheLastSnapshot(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(0, watching(movie("a"), 0, 0))
	tl.polled(30*s, watching(movie("a"), 30*s, 30*s))

	for at := m; at <= 16*m; at += m {
		tl.at(at, play.Unreachable{})
	}

	tl.ended(play.ServerDown, 30*s)
}

func TestL8_AnAnswerStartsTheDownTimeAgain(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(0, watching(movie("a"), 0, 0))
	tl.at(m, play.Unreachable{})
	tl.polled(14*m, watching(movie("a"), 14*m, 14*m))
	tl.at(15*m, play.Unreachable{})
	tl.at(17*m, play.Unreachable{})

	if len(tl.of(play.Closed)) != 0 {
		t.Errorf("closed: %+v", tl.of(play.Closed))
	}
}

func TestL8_GoneAfterALongOutage(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.at(5*s, play.SocketLost{})
	tl.at(m, play.Unreachable{})

	tl.polled(10*m, idle())

	tl.ended(play.ServerDown, 0)
}

func TestL8_GoneAfterATallyfinRestart(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(0, watching(movie("a"), 0, 0))
	tl.at(20*s, play.TallyfinStarted{})

	tl.polled(30*s, idle())

	tl.ended(play.TallyfinRestart, 0)
}

// Open plays are stored, so a restart resumes them however long it took, and
// failures counted before the first snapshot start from the restart.
func TestL8_ARestartOfTallyfinResumesWhatStillPlays(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(0, watching(movie("a"), 0, 0))
	tl.at(60*m, play.TallyfinStarted{})
	tl.at(60*m, play.Unreachable{})

	tl.polled(61*m, watching(movie("a"), 61*m, 61*m))

	tl.opened(1)
	if len(tl.of(play.Closed)) != 0 || len(tl.state.Open) != 1 {
		t.Errorf("closed: %+v", tl.of(play.Closed))
	}
}

// After a gap the old play cannot be said to have lasted until now.
func TestL8_ADifferentItemAfterAGapEndsAtTheLastSnapshot(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(0, watching(movie("a"), 0, 0))

	tl.polled(10*m, watching(movie("b"), 0, 10*m))

	tl.opened(2)
	tl.ended(play.ServerDown, 0)
}

func TestL8_AnAdminClosesOpenPlays(t *testing.T) {
	tl := newTimeline(t)
	stuck := watching(movie("a"), 10*s, 0)
	tl.polled(0, stuck)

	tl.at(30*s, play.AdminClose{})
	tl.polled(60*s, stuck)

	tl.opened(1) // it does not come back until it checks in again
	tl.ended(play.Admin, 30*s)
}

func TestL1_ADroppedWebsocketBreaksContinuity(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.at(s, play.SocketLost{})

	tl.pushed(3*m, idle())

	tl.ended(play.ServerDown, 0) // not "stopped": the snapshots are not continuous
}

func TestL1_AConnectedWebsocketKeepsContinuity(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))

	tl.pushed(3*m, idle())

	tl.ended(play.Stopped, 60*s) // continuous, and the check-in was at 0
}

func TestL1_PollsKeepContinuityWithoutAWebsocket(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.at(s, play.SocketLost{})

	tl.polled(120*s, idle()) // exactly twice the interval

	tl.ended(play.Stopped, 60*s)
}

func TestL13_APlayThatStopsAndResumesAtOnceIsOnePlay(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(m, watching(movie("a"), m, m))
	tl.pushed(m+5*s, idle())

	back := watching(movie("a"), m-2*s, m+20*s)
	back.ID = "session-2" // the client restarted
	events := tl.pushed(m+20*s, back)

	tl.opened(1)
	if len(events) != 2 || events[0].Kind != play.Rejoined || !events[0].GapFrom.Equal(start.Add(m+5*s)) {
		t.Fatalf("%+v", events)
	}
	got := events[0].Play
	if got.ID != "play-1" || got.SessionID != "session-2" || got.EndReason != "" || !got.StoppedAt.IsZero() ||
		got.StartPosition != 0 || got.Position != m-2*s || len(tl.state.Open) != 1 || len(tl.state.Rejoinable) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestL13_WhatIsNotARejoin(t *testing.T) {
	cases := map[string]func(*play.Session) time.Duration{
		"too late":       func(*play.Session) time.Duration { return m + 36*s },
		"too far":        func(s2 *play.Session) time.Duration { s2.Position = 10 * m; return m + 20*s },
		"another device": func(s2 *play.Session) time.Duration { s2.DeviceID = "device-2"; return m + 20*s },
		"another user":   func(s2 *play.Session) time.Duration { s2.UserID = "user-2"; return m + 20*s },
		"another item":   func(s2 *play.Session) time.Duration { s2.Item = movie("b"); return m + 20*s },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			tl := newTimeline(t)
			tl.pushed(0, watching(movie("a"), 0, 0))
			tl.pushed(m, watching(movie("a"), m, m))
			tl.pushed(m+5*s, idle())
			back := watching(movie("a"), m, m+20*s)
			at := change(&back)

			tl.pushed(at, back)

			tl.opened(2)
		})
	}
}

func TestL13_AZeroWindowTurnsRejoinOff(t *testing.T) {
	tl := newTimeline(t)
	tl.settings.RejoinWindow = 0
	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(5*s, idle())

	tl.pushed(5*s, watching(movie("a"), 0, 5*s))

	tl.opened(2)
}

// Jellyfin 12.0 derives Session.Id differently from 10.11 (SCOPE.md L19).
func TestL19_AnUpgradeClosesAtTheRestartAndMakesNoDuplicate(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 0, 0))
	tl.pushed(m, watching(movie("a"), m, m))
	tl.at(m+s, play.ServerRestarting{})
	tl.at(m+s, play.SocketLost{})
	tl.at(2*m, play.Unreachable{})

	upgraded := watching(movie("a"), m, 10*m)
	upgraded.ID = "session-derived-by-12"
	tl.polled(10*m, upgraded)

	tl.opened(2)
	tl.ended(play.ServerRestart, m+s)
	if len(tl.state.Open) != 1 || tl.state.Open[0].SessionID != upgraded.ID {
		t.Errorf("open: %+v", tl.state.Open)
	}
}

// The same upgrade when the announcement was missed.
func TestL19_AnUnannouncedUpgradeMakesNoDuplicate(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(0, watching(movie("a"), 0, 0))
	tl.at(m, play.Unreachable{})

	upgraded := watching(movie("a"), 0, 10*m)
	upgraded.ID = "session-derived-by-12"
	tl.polled(10*m, upgraded)

	tl.ended(play.ServerDown, 0)
	if len(tl.state.Open) != 1 {
		t.Errorf("open: %+v", tl.state.Open)
	}
}

func TestApply_LeavesTheStateItWasGivenAlone(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(0, watching(movie("a"), 0, 0))
	before := tl.state

	play.Apply(before, play.Snapshot{Sessions: []play.Session{watching(movie("a"), m, m)}}, start.Add(m), tl.settings)

	if before.Open[0].Position != 0 || !before.LastSnapshot.Equal(start) {
		t.Errorf("%+v", before)
	}
}

func TestApply_AClockSetBackNeverEndsAPlayBeforeItBegan(t *testing.T) {
	tl := newTimeline(t)
	tl.polled(m, watching(movie("a"), 0, 0))

	tl.at(0, play.ServerRestarting{})

	tl.ended(play.ServerRestart, m)
}

func TestL13_ARejoinPastTheThresholdCountsAsReached(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, watching(movie("a"), 90*m-30*s, 0))
	tl.pushed(5*s, idle())

	tl.pushed(10*s, watching(movie("a"), 90*m+20*s, 10*s))

	if got := tl.state.Open; len(got) != 1 || got[0].ID != "play-1" || !got[0].ReachedWatched {
		t.Errorf("%+v", got)
	}
}
