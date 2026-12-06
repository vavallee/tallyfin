package play

import "time"

// WatchedMode says whose rule decides that a play is watched (L9).
type WatchedMode string

// The modes: the Jellyfin server's rule, or fixed percentages.
const (
	ServerMode WatchedMode = "server"
	FixedMode  WatchedMode = "fixed"
)

// Settings are the values the rules use (docs/SCOPE.md 5.2).
type Settings struct {
	ReconcileInterval    time.Duration
	CheckinGrace         time.Duration
	StaleCloseAfter      time.Duration
	ServerDownCloseAfter time.Duration
	ResumeTolerance      time.Duration
	RejoinWindow         time.Duration
	// MinPlayVideo and MinPlayTrack are the least playing that counts (L10).
	MinPlayVideo, MinPlayTrack time.Duration
	ContinuedSessionThreshold  time.Duration

	WatchedMode WatchedMode
	// Thresholds are the server's, with Tallyfin's percentage for tracks.
	Thresholds Thresholds
	// The percentages and the end margin of fixed mode.
	MoviePercent, EpisodePercent, OtherPercent int
	EndSnap                                    time.Duration

	// LocalSubnets are the server's LocalNetworkSubnets, as it lists them.
	LocalSubnets []string

	// OwnDeviceID is Tallyfin's device, whose session is not a viewer.
	OwnDeviceID string
	// NewID names a new play.
	NewID func() string
}
