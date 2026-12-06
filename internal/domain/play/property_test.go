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
		CheckIn: start.Add(now - time.Duration(r.IntN(3))*time.Minute),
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

// checkPlays fails if two plays are open for one key or one session, or a play
// closed that was not open, or ended before it began.
func checkPlays(t *testing.T, seed uint64, open, reached map[string]bool, state play.State, events []play.Event) {
	t.Helper()
	for _, e := range events {
		if e.Kind == play.Reached {
			if !open[e.Play.ID] || reached[e.Play.ID] {
				t.Fatalf("seed %d: reached twice, or when not open: %+v", seed, e.Play)
			}
			reached[e.Play.ID] = true
			continue
		}
		if e.Kind == play.Closed {
			checkAccount(t, seed, e.Play)
		}
		switch {
		case e.Kind == play.Closed && (!open[e.Play.ID] || e.Play.EndReason == "" || e.Play.StoppedAt.Before(e.Play.StartedAt)):
			t.Fatalf("seed %d: closed %+v (open %v)", seed, e.Play, open[e.Play.ID])
		case e.Kind != play.Closed && open[e.Play.ID]:
			t.Fatalf("seed %d: %s a play already open: %+v", seed, e.Kind, e.Play)
		}
		open[e.Play.ID] = e.Kind != play.Closed
	}
	keys := map[[3]string]bool{}
	sessions := map[string]bool{}
	for _, p := range state.Open {
		key := [3]string{p.SessionID, p.UserID, p.ItemID}
		if keys[key] || sessions[p.SessionID] || !open[p.ID] {
			t.Fatalf("seed %d: open plays %+v", seed, state.Open)
		}
		keys[key], sessions[p.SessionID] = true, true
	}
	stillOpen := 0
	for _, is := range open {
		if is {
			stillOpen++
		}
	}
	if stillOpen != len(state.Open) {
		t.Fatalf("seed %d: %d plays open by events, %d in the state", seed, stillOpen, len(state.Open))
	}
}

func TestApply_NeverTwoOpenPlaysForOneKey(t *testing.T) {
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 0)) // #nosec G404 -- reproducible test input
		tl := newTimeline(t)
		open, reached := map[string]bool{}, map[string]bool{}
		var now time.Duration
		for range 60 {
			// Mostly forwards, sometimes by a clock set back.
			now += time.Duration(r.Int64N(int64(3*time.Minute))) - 10*time.Second

			events := tl.at(now, randomInput(r, now))

			checkPlays(t, seed, open, reached, tl.state, events)
		}
	}
}
