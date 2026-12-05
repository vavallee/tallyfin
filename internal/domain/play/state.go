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
}

// State is what the rules remember about one server between inputs.
type State struct {
	Open []Instance
	// Rejoinable are plays that stopped recently enough to be reopened (L13).
	Rejoinable []Instance
	// Held are plays closed while their session still showed them. The session
	// opens no new play until it checks in again.
	Held []Instance
	// LastSnapshot is when the last snapshot was received.
	LastSnapshot time.Time
	// SocketUp says the websocket has not closed since the last snapshot it sent.
	SocketUp bool
	// Interrupted is set when the next snapshot cannot continue the last one.
	Interrupted EndReason
	// UnreachableSince is the first failure since the last snapshot.
	UnreachableSince time.Time
}

// EventKind is what happened to a play.
type EventKind string

// The events.
const (
	Opened   EventKind = "opened"
	Closed   EventKind = "closed"
	Rejoined EventKind = "rejoined"
)

// Event is a change to one play, for the adapter to store and announce.
type Event struct {
	Kind EventKind
	Play Instance
	// GapFrom is when a rejoined play had stopped.
	GapFrom time.Time
}
