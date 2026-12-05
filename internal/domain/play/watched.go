package play

import (
	"cmp"
	"time"
)

// Class is what kind of media a play is of (docs/SCOPE.md L2).
type Class string

// The recordable classes.
const (
	Movie      Class = "movie"
	Episode    Class = "episode"
	Track      Class = "track"
	MusicVideo Class = "music_video"
	OtherVideo Class = "other_video"
	Audiobook  Class = "audiobook"
	LiveTV     Class = "live_tv"
)

// DefaultTrackPercent is the share of a track that counts as watched.
const DefaultTrackPercent = 50

// Thresholds are what counts as watched: a server's own settings, and for
// tracks Tallyfin's.
type Thresholds struct {
	MinResumePct, MaxResumePct int
	// MinResumeDuration is the runtime below which stopping anywhere past the
	// minimum counts.
	MinResumeDuration time.Duration
	// An audiobook is judged by time: how far in, and how much remains.
	MinAudiobookResume, MaxAudiobookResume time.Duration
	// TrackPercent is the watched_percent setting for tracks; zero means
	// DefaultTrackPercent.
	TrackPercent int
}

// ServerWatched is the "server" mode of rule L9: the mark Jellyfin itself puts
// on a play that stops at position, compared with real servers in
// internal/jellyfin/testdata. Unlike Jellyfin, an unknown runtime is not
// watched, and a track, which Jellyfin marks as it starts, needs TrackPercent
// of its runtime. Live TV has no such mark.
func ServerWatched(class Class, position, runtime time.Duration, t Thresholds) bool {
	if class == LiveTV || position <= 0 || runtime <= 0 {
		return false
	}
	if class == Audiobook {
		return position >= t.MinAudiobookResume &&
			(runtime-position < t.MaxAudiobookResume || position >= runtime)
	}
	// position/runtime against a percentage, without rounding. In Jellyfin's
	// units of 100 ns these products stay far below overflow.
	done, of := int64(position/100)*100, int64(runtime/100)
	if class == Track {
		return done >= int64(cmp.Or(t.TrackPercent, DefaultTrackPercent))*of
	}
	switch {
	case done < int64(t.MinResumePct)*of:
		return false
	case done > int64(t.MaxResumePct)*of, position >= runtime-time.Second:
		return true
	}
	return runtime < t.MinResumeDuration
}

// fixedFloorPct is where, in fixed mode, a return counts as starting again (L5).
const fixedFloorPct = 5

// reached says whether position is as far as watched needs, in either mode.
func (st Settings) reached(class Class, position, runtime time.Duration) bool {
	if st.WatchedMode != FixedMode {
		return ServerWatched(class, position, runtime, st.Thresholds)
	}
	if class == LiveTV || position <= 0 || runtime <= 0 {
		return false
	}
	return !percentBelow(position, runtime, st.fixedPercent(class)) || runtime-position <= st.EndSnap
}

func (st Settings) fixedPercent(class Class) int {
	switch class {
	case Movie:
		return st.MoviePercent
	case Episode:
		return st.EpisodePercent
	case Track:
		return cmp.Or(st.Thresholds.TrackPercent, DefaultTrackPercent)
	}
	return st.OtherPercent
}

// percentBelow says whether position is less than percent of a known runtime,
// without rounding.
func percentBelow(position, runtime time.Duration, percent int) bool {
	return runtime > 0 && int64(position/100)*100 < int64(percent)*int64(runtime/100)
}
