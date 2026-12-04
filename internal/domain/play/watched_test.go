package play_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

const tick = 100 * time.Nanosecond // Jellyfin's unit

// recordedCase is one stop on a real server (docs/ROADMAP.md V3).
type recordedCase struct {
	Configuration struct {
		MinResumePct, MaxResumePct, MinResumeDurationSeconds, MinAudiobookResume, MaxAudiobookResume int
	}
	Type                                string
	RunTimeTicks, PlaybackPositionTicks int64
	PlayedAfterStart, Played            bool
}

func recordedCases(t *testing.T, version string) []recordedCase {
	t.Helper()
	file := filepath.Join("..", "..", "jellyfin", "testdata", "jellyfin", version, "v3", "played.200.json")
	body, err := os.ReadFile(file) // #nosec G304 -- committed fixtures
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Items []recordedCase }
	if err := json.Unmarshal(body, &out); err != nil || len(out.Items) == 0 {
		t.Fatalf("%s: %v", file, err)
	}
	return out.Items
}

func TestServerModeWatched_AgreesWithJellyfinPlayed(t *testing.T) {
	classes := map[string]play.Class{"Movie": play.Movie, "AudioBook": play.Audiobook, "Audio": play.Track, "Trailer": play.OtherVideo}
	for _, version := range []string{"10.11.11", "12.0.0", "12.4.0"} {
		compared, markedAtStart := 0, 0
		for _, c := range recordedCases(t, version) {
			// Jellyfin marks what cannot be resumed as played when it starts,
			// whatever happens next; there is no stop rule to agree with.
			if c.PlayedAfterStart {
				markedAtStart++
				if !c.Played || (c.Type != "Audio" && c.Type != "Trailer") {
					t.Errorf("%s: %+v", version, c)
				}
				continue
			}
			compared++
			got := play.ServerWatched(classes[c.Type], time.Duration(c.PlaybackPositionTicks)*tick,
				time.Duration(c.RunTimeTicks)*tick, thresholds(c))

			if got != c.Played {
				t.Errorf("%s %s at %d of %d with %+v: %v, Jellyfin says %v",
					version, c.Type, c.PlaybackPositionTicks, c.RunTimeTicks, c.Configuration, got, c.Played)
			}
		}
		if compared < 40 || markedAtStart == 0 {
			t.Errorf("%s: %d compared, %d marked at the start", version, compared, markedAtStart)
		}
	}
}

func thresholds(c recordedCase) play.Thresholds {
	minutes := func(n int) time.Duration { return time.Duration(n) * time.Minute }
	return play.Thresholds{
		MinResumePct: c.Configuration.MinResumePct, MaxResumePct: c.Configuration.MaxResumePct,
		MinResumeDuration:  time.Duration(c.Configuration.MinResumeDurationSeconds) * time.Second,
		MinAudiobookResume: minutes(c.Configuration.MinAudiobookResume),
		MaxAudiobookResume: minutes(c.Configuration.MaxAudiobookResume),
	}
}

// Where Tallyfin knowingly differs, and what no fixture shows (SCOPE.md L9).
func TestServerWatched_WhatNeedsARuntime(t *testing.T) {
	defaults := play.Thresholds{MinResumePct: 5, MaxResumePct: 90, MinResumeDuration: 5 * time.Minute}
	for name, got := range map[string]bool{
		"unknown runtime":  play.ServerWatched(play.Movie, time.Hour, 0, defaults),
		"live television":  play.ServerWatched(play.LiveTV, time.Hour, time.Hour, defaults),
		"nothing was seen": play.ServerWatched(play.Movie, 0, time.Minute, play.Thresholds{MaxResumePct: 100, MinResumeDuration: time.Hour}),
	} {
		if got {
			t.Errorf("%s counts as watched", name)
		}
	}
}

// Jellyfin marks a track played when it starts, so a track has Tallyfin's own
// rule: a share of its runtime, whatever the server's settings (SCOPE.md L9).
func TestServerWatched_ATrackNeedsItsOwnShare(t *testing.T) {
	server := play.Thresholds{MinResumePct: 5, MaxResumePct: 90, MinResumeDuration: 5 * time.Minute}
	chosen := server
	chosen.TrackPercent = 85
	const runtime = 200 * time.Second
	for _, c := range []struct {
		name     string
		position time.Duration
		t        play.Thresholds
		want     bool
	}{
		{"skipped", 11 * time.Second, server, false},
		{"just under half", 100*time.Second - tick, server, false},
		{"half", 100 * time.Second, server, true},
		{"half with 85 chosen", 100 * time.Second, chosen, false},
		{"85 percent", 170 * time.Second, chosen, true},
	} {
		if got := play.ServerWatched(play.Track, c.position, runtime, c.t); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
