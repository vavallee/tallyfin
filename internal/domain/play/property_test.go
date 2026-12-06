package play_test

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

func randomSession(r *rand.Rand, now time.Duration) play.Session {
	ids := []string{"1", "2", "3"}
	pick := func() string { return ids[r.IntN(len(ids))] }
	out := play.Session{
		ID: "session-" + pick(), UserID: "user-" + pick(), DeviceID: "device-" + pick(),
		Position: time.Duration(r.Int64N(int64(feature))), Paused: r.IntN(4) == 0, Excluded: r.IntN(10) == 0,
		CheckIn:       start.Add(now - time.Duration(r.IntN(3))*time.Minute),
		RemoteAddress: "192.168.1." + pick(), PlayMethod: []string{"DirectPlay", "Transcode"}[r.IntN(2)],
	}
	if r.IntN(4) != 0 {
		kinds := []string{"Movie", "Episode", "Audio", "Trailer"}
		out.Item = &play.Item{ID: "item-" + pick(), Type: kinds[r.IntN(len(kinds))], Runtime: feature}
	}
	return out
}

func randomInput(r *rand.Rand, now time.Duration) play.Input {
	switch r.IntN(12) {
	case 0:
		return play.SocketLost{}
	case 1:
		return play.Unreachable{}
	case 2:
		return play.ServerRestarting{}
	case 3:
		return play.TallyfinStarted{}
	case 4:
		return play.AdminClose{}
	}
	sessions := make([]play.Session, r.IntN(5))
	for i := range sessions {
		sessions[i] = randomSession(r, now)
	}
	return play.Snapshot{Sessions: sessions, Pushed: r.IntN(2) == 0}
}

// checkAccount is the invariant of L6.
func checkAccount(t *testing.T, seed uint64, p play.Instance) {
	t.Helper()
	parts := []time.Duration{p.PlayedFor, p.PausedFor, p.UnobservedFor}
	for _, part := range parts {
		if part < 0 || part%time.Millisecond != 0 {
			t.Fatalf("seed %d: %v", seed, parts)
		}
	}
	if length := p.StoppedAt.Sub(p.StartedAt); p.PlayedFor+p.PausedFor+p.UnobservedFor != length {
		t.Fatalf("seed %d: %v of a play of %v, closed as %s", seed, parts, length, p.EndReason)
	}
}

// ledger is what the events of one timeline have said.
type ledger struct {
	t             *testing.T
	seed          uint64
	open, reached map[string]bool
}

// note fails on a play that closed without being open, opened while open, ended
// before it began, or reached watched twice.
func (l ledger) note(e play.Event) {
	l.t.Helper()
	id := e.Play.ID
	switch {
	case e.Kind == play.Restreamed:
		if !l.open[id] || e.Change == nil || e.Play.Segment.Ordinal != e.Change.Previous.Ordinal+1 {
			l.t.Fatalf("seed %d: stream change %+v of %+v", l.seed, e.Change, e.Play)
		}
	case e.Kind == play.Reached:
		if !l.open[id] || l.reached[id] {
			l.t.Fatalf("seed %d: reached twice, or when not open: %+v", l.seed, e.Play)
		}
		l.reached[id] = true
	case e.Kind == play.Closed:
		checkAccount(l.t, l.seed, e.Play)
		if !l.open[id] || e.Play.EndReason == "" || e.Play.StoppedAt.Before(e.Play.StartedAt) {
			l.t.Fatalf("seed %d: closed %+v (open %v)", l.seed, e.Play, l.open[id])
		}
		l.open[id] = false
	case l.open[id]:
		l.t.Fatalf("seed %d: %s a play already open: %+v", l.seed, e.Kind, e.Play)
	default:
		l.open[id] = true
	}
}

// check fails if two plays are open for one key or one session, or the state and
// the events disagree about what is open.
func (l ledger) check(state play.State, events []play.Event) {
	l.t.Helper()
	for _, e := range events {
		l.note(e)
	}
	keys := map[[3]string]bool{}
	sessions := map[string]bool{}
	for _, p := range state.Open {
		key := [3]string{p.SessionID, p.UserID, p.ItemID}
		if keys[key] || sessions[p.SessionID] || !l.open[p.ID] {
			l.t.Fatalf("seed %d: open plays %+v", l.seed, state.Open)
		}
		keys[key], sessions[p.SessionID] = true, true
	}
	stillOpen := 0
	for _, is := range l.open {
		if is {
			stillOpen++
		}
	}
	if stillOpen != len(state.Open) {
		l.t.Fatalf("seed %d: %d plays open by events, %d in the state", l.seed, stillOpen, len(state.Open))
	}
}

func TestApply_NeverTwoOpenPlaysForOneKey(t *testing.T) {
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 0)) // #nosec G404 -- reproducible test input
		tl := newTimeline(t)
		plays := ledger{t: t, seed: seed, open: map[string]bool{}, reached: map[string]bool{}}
		var now time.Duration
		for range 60 {
			// Mostly forwards, sometimes by a clock set back.
			now += time.Duration(r.Int64N(int64(3*time.Minute))) - 10*time.Second

			events := tl.at(now, randomInput(r, now))

			plays.check(tl.state, events)
		}
	}
}
