package play

import (
	"slices"
	"time"
)

// credit counts the time from where p was last counted to until at (L6): by the
// state p was in, or as unobserved. Playing is believed only until
// checkin_grace after the last check-in. Times are whole milliseconds, so
// nothing is rounded.
func (a *application) credit(p *Instance, at time.Time, observed bool) {
	d := at.Sub(p.CreditedTo)
	if d <= 0 {
		return
	}
	limit := p.CheckInAt.Add(a.settings.CheckinGrace)
	overdue := max(at.Sub(later(limit, p.CreditedTo)), 0)
	switch {
	case !observed:
		p.UnobservedFor += d
		p.OverdueUnobserved += overdue
	case p.Paused:
		p.PausedFor += d
		p.OverduePaused += overdue
	default:
		p.PlayedFor += d - overdue
		p.UnobservedFor += overdue
		p.OverdueUnobserved += overdue
	}
	p.CreditedTo = at
}

// endAt takes back what was counted after at and returns when p ended. Only
// overdue time can be taken back, so a clock set back does not shorten a play.
func (p *Instance) endAt(at time.Time) time.Time {
	excess := min(max(p.CreditedTo.Sub(at), 0), p.OverduePaused+p.OverdueUnobserved)
	unobserved := min(excess, p.OverdueUnobserved)
	p.UnobservedFor -= unobserved
	p.PausedFor -= excess - unobserved
	p.CreditedTo = p.CreditedTo.Add(-excess)
	p.OverduePaused, p.OverdueUnobserved = 0, 0
	return p.CreditedTo
}

// judge decides, as p closes, whether it was watched (L9) and counts (L10).
func (st Settings) judge(p *Instance) {
	p.Watched = st.reached(p.Class, p.Position, p.Runtime)
	p.Percent = nil
	if p.Class != LiveTV && p.Runtime > 0 {
		percent := min(float64(p.Position)*100/float64(p.Runtime), 100)
		p.Percent = &percent
	}
	p.Rule = st.rule(p.Class)
	p.Counted = p.PlayedFor >= st.minPlay(p.Class, p.Runtime)
}

func (st Settings) rule(class Class) WatchedRule {
	if st.WatchedMode == FixedMode {
		return WatchedRule{Mode: FixedMode, Percent: st.fixedPercent(class), EndSnap: st.EndSnap}
	}
	return WatchedRule{Mode: ServerMode, Thresholds: st.Thresholds}
}

// shortTrack is the runtime below which any playing of a track counts.
const shortTrack = 30 * time.Second

func (st Settings) minPlay(class Class, runtime time.Duration) time.Duration {
	switch {
	case class != Track:
		return st.MinPlayVideo
	case runtime > 0 && runtime < shortTrack:
		return 0
	}
	return st.MinPlayTrack
}

// initial is rule L14: nothing of this viewer's and class stopped just before.
func (a *application) initial(p Instance) bool {
	return !slices.ContainsFunc(a.state.Stops, func(stop Stop) bool {
		return stop.UserID == p.UserID && stop.DeviceID == p.DeviceID && stop.Class == p.Class &&
			a.now.Sub(stop.At) < a.settings.ContinuedSessionThreshold
	})
}

// forgetStops drops the stops too old to be continued.
func (a *application) forgetStops() {
	a.state.Stops = slices.DeleteFunc(a.state.Stops, func(stop Stop) bool {
		return a.now.Sub(stop.At) >= a.settings.ContinuedSessionThreshold
	})
}

// join adds the additional users not yet seen to p's participants (L17). It
// does not write to the slice p had.
func (p *Instance) join(userIDs []string) {
	for _, id := range userIDs {
		if id != p.UserID && !slices.Contains(p.Participants, id) {
			p.Participants = append(slices.Clip(p.Participants), id)
		}
	}
}

// reach marks a check-in that got as far as watched, and announces the first.
func (a *application) reach(p *Instance) {
	if p.ReachedWatched || !a.settings.reached(p.Class, p.Position, p.Runtime) {
		return
	}
	p.ReachedWatched = true
	a.events = append(a.events, Event{Kind: Reached, Play: *p})
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
