package play

import "time"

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

// Thresholds are a server's own settings for what counts as played.
type Thresholds struct {
	MinResumePct, MaxResumePct int
	// MinResumeDuration is the runtime below which stopping anywhere past the
	// minimum counts.
	MinResumeDuration time.Duration
	// An audiobook is judged by time: how far in, and how much remains.
	MinAudiobookResume, MaxAudiobookResume time.Duration
}

// ServerWatched is the "server" mode of rule L9: the mark Jellyfin itself puts
// on a play that stops at position, compared with real servers in
// internal/jellyfin/testdata. Unlike Jellyfin, an unknown runtime is not
// watched. Live TV has no such mark.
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
	switch {
	case done < int64(t.MinResumePct)*of:
		return false
	case done > int64(t.MaxResumePct)*of, position >= runtime-time.Second:
		return true
	}
	return runtime < t.MinResumeDuration
}
