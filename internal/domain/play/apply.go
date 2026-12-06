package play

import (
	"slices"
	"time"
)

// DefaultSettings are the defaults of docs/SCOPE.md 5.2. The thresholds are
// Jellyfin's own defaults, for use until a server's are read. The caller sets
// OwnDeviceID and NewID.
func DefaultSettings() Settings {
	return Settings{
		ReconcileInterval:    time.Minute,
		CheckinGrace:         time.Minute,
		StaleCloseAfter:      5 * time.Minute,
		ServerDownCloseAfter: 15 * time.Minute,
		ResumeTolerance:      time.Minute,
		RejoinWindow:         30 * time.Second,
		MinPlayVideo:         2 * time.Minute,
		MinPlayTrack:         15 * time.Second,

		ContinuedSessionThreshold: 15 * time.Second,
		WatchedMode:               ServerMode,
		Thresholds: Thresholds{
			MinResumePct: 5, MaxResumePct: 90, MinResumeDuration: 5 * time.Minute,
			MinAudiobookResume: 5 * time.Minute, MaxAudiobookResume: 5 * time.Minute,
			TrackPercent: DefaultTrackPercent,
		},
		MoviePercent: 85, EpisodePercent: 85, OtherPercent: 85,
		EndSnap: 10 * time.Second,
	}
}

// Apply is the lifecycle of plays on one server: what the state becomes when in
// happens at now, and which plays changed. It does not modify state. now is
// read to the millisecond.
func Apply(state State, in Input, now time.Time, settings Settings) (State, []Event) {
	state.Open = slices.Clone(state.Open)
	state.Held = slices.Clone(state.Held)
	state.Rejoinable = slices.Clone(state.Rejoinable)
	state.Stops = slices.Clone(state.Stops)
	now = now.Truncate(time.Millisecond)
	a := &application{state: state, now: now, settings: settings}
	switch in := in.(type) {
	case Snapshot:
		a.snapshot(in)
	case SocketLost:
		a.state.SocketUp = false
	case Unreachable:
		a.unreachable()
	case ServerRestarting:
		a.closeAll(now, ServerRestart)
		a.state.SocketUp = false
	case TallyfinStarted:
		// Failures are counted again from here: nothing was asked while down.
		a.state.SocketUp, a.state.Interrupted, a.state.UnreachableSince = false, TallyfinRestart, time.Time{}
	case AdminClose:
		a.state.Held = append(a.state.Held, a.state.Open...)
		a.closeAll(now, Admin)
	}
	return a.state, a.events
}

// application is one call of Apply.
type application struct {
	state    State
	events   []Event
	now      time.Time
	settings Settings
}

// close counts p's time to at, judges it and ends it.
func (a *application) close(p Instance, at time.Time, reason EndReason) {
	a.credit(&p, at, a.continuity().continuous)
	p.StoppedAt, p.EndReason = p.endAt(at), reason
	p.Segment.From = earlier(p.Segment.From, p.StoppedAt)
	a.settings.judge(&p)
	a.state.Stops = append(a.state.Stops, Stop{UserID: p.UserID, DeviceID: p.DeviceID, Class: p.Class, At: p.StoppedAt})
	a.events = append(a.events, Event{Kind: Closed, Play: p})
	if reason == Stopped {
		a.state.Rejoinable = append(a.state.Rejoinable, p)
	}
}

func (a *application) closeAll(at time.Time, reason EndReason) {
	for _, p := range a.state.Open {
		a.close(p, at, reason)
	}
	a.state.Open = nil
}

// unreachable closes the plays of a server that has not answered for
// server_down_close_after. Until then nothing is known to have stopped (C20).
func (a *application) unreachable() {
	if a.state.UnreachableSince.IsZero() {
		a.state.UnreachableSince = a.now
	}
	if a.now.Sub(a.state.UnreachableSince) >= a.settings.ServerDownCloseAfter {
		a.closeAll(a.state.LastSnapshot, ServerDown)
	}
}
