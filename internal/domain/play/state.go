package play

import "time"

// EndReason is why a play closed (docs/SCOPE.md L8).
type EndReason string

// The end reasons.
const (
	Stopped         EndReason = "stopped"
	ItemChange      EndReason = "item_change"
	Restart         EndReason = "restart"
	ServerRestart   EndReason = "server_restart"
	Stale           EndReason = "stale"
	ServerDown      EndReason = "server_down"
	TallyfinRestart EndReason = "tallyfin_restart"
	Admin           EndReason = "admin"
)

// Instance is one play of one item by one user in one session (L3). It is
// stored while open, so that a Tallyfin restart resumes it.
type Instance struct {
	ID                                  string
	SessionID, UserID, DeviceID, ItemID string
	Class                               Class
	Runtime                             time.Duration
	// StoppedAt and EndReason are zero while the play is open.
	StartedAt, StoppedAt time.Time
	EndReason            EndReason
	// Position is where the client last checked in; what the server
	// extrapolates between check-ins is not kept.
	StartPosition, Position time.Duration
	// CheckIn is the last LastPlaybackCheckIn seen, and CheckInAt when
	// Tallyfin first saw it.
	CheckIn, CheckInAt time.Time
	Paused             bool
	// ReachedWatched says a check-in got as far as the watched threshold,
	// which makes a return to the beginning a new play (L5).
	ReachedWatched bool

	// PlayedFor, PausedFor and UnobservedFor are whole milliseconds and
	// together are the time from StartedAt to CreditedTo (L6). PlayedFor is the
	// play's duration (L11).
	PlayedFor, PausedFor, UnobservedFor time.Duration
	CreditedTo                          time.Time
	// OverduePaused and OverdueUnobserved are the parts of PausedFor and
	// UnobservedFor counted after checkin_grace ran out. They are taken back if
	// the play turns out to have ended when it did.
	OverduePaused, OverdueUnobserved time.Duration
	PauseCount                       int
	// Initial says the viewer was not continuing from a play just before (L14).
	Initial bool
	// Participants are the session's additional users (L17). The play is
	// UserID's; they are not credited with it.
	Participants []string

	RemoteAddress string
	Network       Network
	// InitialPlayMethod is the play method of the first segment.
	InitialPlayMethod string
	// Segment is the current stream segment (L15). It ends when another opens,
	// or with the play.
	Segment Segment
	// Now is what only the latest snapshot says, for live activity.
	Now Gauges
	// Live is set for live TV.
	Live *LiveChannel

	// What follows is set when the play closes (L9, L10). Percent is nil for
	// live TV and for an unknown runtime.
	Watched, Counted bool
	Percent          *float64
	Rule             WatchedRule
}

// WatchedRule is the rule a play was judged by, stored with it (L9).
type WatchedRule struct {
	Mode WatchedMode
	// Thresholds apply in server mode.
	Thresholds Thresholds
	// Percent and EndSnap apply in fixed mode.
	Percent int
	EndSnap time.Duration
}

// Stop is when a viewer last stopped playing a class of media (L14).
type Stop struct {
	UserID, DeviceID string
	Class            Class
	At               time.Time
}

// State is what the rules remember about one server between inputs.
type State struct {
	Open []Instance
	// Rejoinable are plays that stopped recently enough to be reopened (L13).
	Rejoinable []Instance
	// Held are plays closed while their session still showed them. The session
	// opens no new play until it checks in again.
	Held []Instance
	// Stops are the stops recent enough that a play now would continue them.
	Stops []Stop
	// LastSnapshot is when the last snapshot was received.
	LastSnapshot time.Time
	// SocketUp says the websocket has not closed since the last snapshot it sent.
	SocketUp bool
	// Interrupted is set when the next snapshot cannot continue the last one.
	Interrupted EndReason
	// UnreachableSince is the first failure since the last snapshot.
	UnreachableSince time.Time
	// SharedAddresses are private addresses that so many users share that they
	// cannot be classified: most likely a proxy the server does not know.
	SharedAddresses []string
}

// EventKind is what happened to a play.
type EventKind string

// The events.
const (
	Opened   EventKind = "opened"
	Closed   EventKind = "closed"
	Rejoined EventKind = "rejoined"
	// Watched is the first check-in of a play to reach the watched threshold.
	Reached EventKind = "watched"
	// Restreamed is a new stream segment of a play (L15).
	Restreamed EventKind = "stream_change"
)

// Event is a change to one play, for the adapter to store and announce.
type Event struct {
	Kind EventKind
	Play Instance
	// GapFrom is when a rejoined play had stopped.
	GapFrom time.Time
	// Change is set on a stream change.
	Change *StreamChange
}
