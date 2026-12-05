package play_test

import (
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

func TestL2_SessionsThatAreIgnored(t *testing.T) {
	own := watching(movie("a"), 0, 0)
	own.DeviceID = ownDevice
	excluded := watching(movie("a"), 0, 0)
	excluded.Excluded = true
	ignored := map[string]play.Session{
		"Tallyfin's own device": own,
		"no NowPlayingItem":     idle(),
		"excluded":              excluded,
		"a local trailer":       watching(&play.Item{ID: "x", Type: "Trailer", ExtraType: "Trailer"}, 0, 0),
		"behind the scenes":     watching(&play.Item{ID: "x", Type: "Video", ExtraType: "BehindTheScenes"}, 0, 0),
		"Trailer":               watching(&play.Item{ID: "x", Type: "Trailer"}, 0, 0),
		"Photo":                 watching(&play.Item{ID: "x", Type: "Photo"}, 0, 0),
		"Book":                  watching(&play.Item{ID: "x", Type: "Book"}, 0, 0),
		"a folder":              watching(&play.Item{ID: "x", Type: "Folder"}, 0, 0),
		"no item id":            watching(&play.Item{Type: "Movie"}, 0, 0),
	}
	for name, session := range ignored {
		tl := newTimeline(t)

		tl.polled(0, session)

		if len(tl.events) != 0 || len(tl.state.Open) != 0 {
			t.Errorf("%s: %+v", name, tl.events)
		}
	}
}

func TestL2_Classes(t *testing.T) {
	for kind, want := range map[string]play.Class{
		"Movie": play.Movie, "Episode": play.Episode, "Audio": play.Track, "MusicVideo": play.MusicVideo,
		"Video": play.OtherVideo, "AudioBook": play.Audiobook, "TvChannel": play.LiveTV,
		"LiveTvProgram": play.LiveTV, "Recording": play.OtherVideo,
	} {
		tl := newTimeline(t)

		tl.polled(0, watching(&play.Item{ID: "x", Type: kind}, 0, 0))

		if got := tl.opened(1)[0].Class; got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
}

// Fixed mode: the class's percentage, or within end_snap of the end (L9).
func TestL5_FixedModeThresholdPerClass(t *testing.T) {
	cases := []struct {
		kind    string
		percent func(*play.Settings)
	}{
		{"Movie", func(st *play.Settings) { st.MoviePercent = 50 }},
		{"Episode", func(st *play.Settings) { st.EpisodePercent = 50 }},
		{"Video", func(st *play.Settings) { st.OtherPercent = 50 }},
		{"Audio", func(st *play.Settings) { st.Thresholds.TrackPercent = 50 }},
	}
	for _, c := range cases {
		tl := newTimeline(t)
		tl.settings.WatchedMode = play.FixedMode
		tl.settings.MoviePercent, tl.settings.EpisodePercent, tl.settings.OtherPercent = 99, 99, 99
		tl.settings.Thresholds.TrackPercent = 99
		c.percent(&tl.settings)
		item := &play.Item{ID: "x", Type: c.kind, Runtime: song}

		tl.polled(0, watching(item, song*6/10, 0))

		if !tl.opened(1)[0].ReachedWatched {
			t.Errorf("%s: not reached", c.kind)
		}
	}
}

func TestL5_WhatNeverReachesWatched(t *testing.T) {
	for name, item := range map[string]*play.Item{
		"no runtime": {ID: "x", Type: "Movie"},
		"live":       {ID: "x", Type: "TvChannel", Runtime: song},
	} {
		for _, mode := range []play.WatchedMode{play.ServerMode, play.FixedMode} {
			tl := newTimeline(t)
			tl.settings.WatchedMode = mode

			tl.polled(0, watching(item, song, 0))

			if tl.opened(1)[0].ReachedWatched {
				t.Errorf("%s in %s mode: reached", name, mode)
			}
		}
	}
}

func TestL5_FixedModeSnapsTheEnd(t *testing.T) {
	tl := newTimeline(t)
	tl.settings.WatchedMode = play.FixedMode
	tl.settings.MoviePercent = 100

	tl.polled(0, watching(movie("a"), feature-10*s, 0))

	if !tl.opened(1)[0].ReachedWatched {
		t.Error("not reached 10 s from the end")
	}
}
