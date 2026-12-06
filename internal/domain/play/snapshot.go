package play

import (
	"slices"
	"time"
)

// continuity says whether a snapshot continues the last one (L1), and if not,
// why a play that is gone has ended.
type continuity struct {
	continuous bool
	reason     EndReason
}

func (a *application) continuity() continuity {
	switch {
	case a.state.Interrupted != "":
		return continuity{reason: a.state.Interrupted}
	case a.state.SocketUp, a.now.Sub(a.state.LastSnapshot) <= 2*a.settings.ReconcileInterval:
		return continuity{continuous: true}
	}
	return continuity{reason: ServerDown}
}

// snapshot ends the plays the sessions no longer show before it opens new ones,
// so that a play which moved to another session can rejoin (L13).
func (a *application) snapshot(in Snapshot) {
	c := a.continuity()
	shown := a.recordable(in.Sessions)
	a.state.SharedAddresses = shared(in.Sessions)
	a.release(shown)
	a.follow(shown, in.Sessions, c)
	a.forgetRejoinable()
	a.forgetStops()
	a.openNew(shown)

	a.state.LastSnapshot, a.state.UnreachableSince, a.state.Interrupted = a.now, time.Time{}, ""
	a.state.SocketUp = a.state.SocketUp || in.Pushed
}

// recordable are the sessions that count (L2), one for each session id.
func (a *application) recordable(sessions []Session) []Session {
	seen := map[string]bool{}
	var out []Session
	for _, s := range sessions {
		if !seen[s.ID] && a.settings.records(s) {
			seen[s.ID] = true
			out = append(out, s)
		}
	}
	return out
}

func find(sessions []Session, id string) (Session, bool) {
	i := slices.IndexFunc(sessions, func(s Session) bool { return s.ID == id })
	if i < 0 {
		return Session{}, false
	}
	return sessions[i], true
}

// shows says whether s still plays what p is a play of (L3, L4).
func (p Instance) shows(s Session) bool {
	return p.SessionID == s.ID && p.UserID == s.UserID && p.ItemID == s.Item.ID
}

// replacedIn says whether p's session now shows another item or user, recorded
// or not.
func (p Instance) replacedIn(sessions []Session) bool {
	return slices.ContainsFunc(sessions, func(s Session) bool {
		return s.ID == p.SessionID && s.Item != nil && !p.shows(s)
	})
}

// release forgets the held plays whose session has checked in again or shows
// something else.
func (a *application) release(shown []Session) {
	a.state.Held = slices.DeleteFunc(a.state.Held, func(p Instance) bool {
		s, ok := find(shown, p.SessionID)
		return !ok || !p.shows(s) || !s.CheckIn.Equal(p.CheckIn)
	})
}

// follow brings each open play up to date, or ends it (L4, L5, L8).
func (a *application) follow(shown, all []Session, c continuity) {
	open := a.state.Open
	a.state.Open = nil
	for _, p := range open {
		s, ok := find(shown, p.SessionID)
		switch {
		case ok && p.shows(s):
			a.proceed(p, s, c.continuous)
		case !c.continuous:
			a.close(p, a.state.LastSnapshot, c.reason)
		case p.replacedIn(all):
			a.close(p, a.now, ItemChange)
		default:
			a.close(p, earlier(a.now, p.CheckInAt.Add(a.settings.CheckinGrace)), Stopped)
		}
	}
}

// proceed continues p with what its session shows now.
func (a *application) proceed(p Instance, s Session, observed bool) {
	checkedIn := !s.CheckIn.Equal(p.CheckIn)
	if checkedIn && a.restarted(p, s) {
		a.close(p, a.now, Restart)
		a.open(s)
		return
	}
	a.credit(&p, a.now, observed)
	if s.Paused && !p.Paused {
		p.PauseCount++
	}
	p.Paused, p.Runtime = s.Paused, s.Item.Runtime
	p.join(s.AdditionalUserIDs)
	if checkedIn {
		p.checkIn(s, a.now)
		a.reach(&p)
	}
	a.locate(&p, s)
	a.stream(&p, s)
	if !p.Paused && a.now.Sub(p.CheckInAt) >= a.settings.StaleCloseAfter {
		a.state.Held = append(a.state.Held, p)
		a.close(p, p.CheckInAt.Add(a.settings.CheckinGrace), Stale)
		return
	}
	a.state.Open = append(a.state.Open, p)
}

// restarted is rule L5: watched, then back before the point of resuming.
func (a *application) restarted(p Instance, s Session) bool {
	floor := a.settings.Thresholds.MinResumePct
	if a.settings.WatchedMode == FixedMode {
		floor = fixedFloorPct
	}
	return p.ReachedWatched && percentBelow(s.Position, s.Item.Runtime, floor)
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// forgetRejoinable drops the plays that stopped too long ago to be reopened.
func (a *application) forgetRejoinable() {
	a.state.Rejoinable = slices.DeleteFunc(a.state.Rejoinable, func(p Instance) bool {
		return a.now.Sub(p.StoppedAt) > a.settings.RejoinWindow
	})
}

// openNew starts a play for each session that has none.
func (a *application) openNew(shown []Session) {
	for _, s := range shown {
		showing := func(p Instance) bool { return p.shows(s) }
		if slices.ContainsFunc(a.state.Open, showing) || slices.ContainsFunc(a.state.Held, showing) {
			continue
		}
		if !a.rejoin(s) {
			a.open(s)
		}
	}
}

func (a *application) open(s Session) {
	p := Instance{
		ID:        a.settings.NewID(),
		SessionID: s.ID, UserID: s.UserID, DeviceID: s.DeviceID, ItemID: s.Item.ID,
		Class: classes[s.Item.Type], Runtime: s.Item.Runtime,
		StartedAt: a.now, CreditedTo: a.now, StartPosition: s.Position, Paused: s.Paused,
	}
	p.checkIn(s, a.now)
	p.join(s.AdditionalUserIDs)
	p.Initial = a.initial(p)
	a.locate(&p, s)
	p.InitialPlayMethod = s.PlayMethod
	p.Segment = Segment{Ordinal: 1, From: a.now, Projection: project(s)}
	p.Now, p.Live = gauges(s, p.Segment.Projection), liveChannel(p.Class, *s.Item)
	p.ReachedWatched = a.settings.reached(p.Class, p.Position, p.Runtime)
	a.events = append(a.events, Event{Kind: Opened, Play: p})
	if p.ReachedWatched {
		a.events = append(a.events, Event{Kind: Reached, Play: p})
	}
	a.state.Open = append(a.state.Open, p)
}

// checkIn takes the client's position, which makes nothing overdue.
func (p *Instance) checkIn(s Session, now time.Time) {
	p.CheckIn, p.CheckInAt, p.Position = s.CheckIn, now, s.Position
	p.OverduePaused, p.OverdueUnobserved = 0, 0
}

// rejoin reopens a play the same viewer stopped a moment ago at about the same
// place (L13).
func (a *application) rejoin(s Session) bool {
	if a.settings.RejoinWindow <= 0 || s.DeviceID == "" {
		return false
	}
	i := slices.IndexFunc(a.state.Rejoinable, func(p Instance) bool {
		return p.UserID == s.UserID && p.DeviceID == s.DeviceID && p.ItemID == s.Item.ID &&
			(s.Position-p.Position).Abs() <= a.settings.ResumeTolerance
	})
	if i < 0 {
		return false
	}
	p := a.state.Rejoinable[i]
	a.state.Rejoinable = slices.Delete(a.state.Rejoinable, i, i+1)
	gapFrom := p.StoppedAt
	a.credit(&p, a.now, false)
	p.SessionID, p.StoppedAt, p.EndReason, p.Paused = s.ID, time.Time{}, "", s.Paused
	p.Watched, p.Counted, p.Percent, p.Rule = false, false, nil, WatchedRule{}
	p.checkIn(s, a.now)
	p.join(s.AdditionalUserIDs)
	a.events = append(a.events, Event{Kind: Rejoined, Play: p, GapFrom: gapFrom})
	a.reach(&p)
	a.locate(&p, s)
	next := project(s)
	p.Now, p.Live = gauges(s, next), liveChannel(p.Class, *s.Item)
	a.restream(&p, next, CauseRejoin, differences(p.Segment.Projection, next), false)
	a.state.Open = append(a.state.Open, p)
	return true
}
