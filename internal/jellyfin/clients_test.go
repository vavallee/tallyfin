package jellyfin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

// timeline is what a server showed while the web client was driven, and what
// the client reported to it (test/integration/jellyfin/clients_test.go).
type timeline struct {
	Items []struct {
		At       int64
		Action   string
		Sessions json.RawMessage
	}
	Reports []struct{ Action, Route string }
}

// replay returns what Tallyfin's client reads when the fake plays a recording.
func replay(t *testing.T, file string) (recorded timeline, polls [][]jellyfin.Session) {
	t.Helper()
	body, err := os.ReadFile(file) // #nosec G304 -- committed fixtures
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &recorded); err != nil || len(recorded.Items) == 0 {
		t.Fatalf("%s: %v", file, err)
	}
	c, f, _ := setup(t, fake.Options{State: full()}, "")
	var steps []fake.Step
	for _, item := range recorded.Items {
		steps = append(steps, fake.Step{At: time.Duration(item.At) * time.Millisecond, Recorded: item.Sessions})
	}
	f.Script(steps...)
	for {
		_, more, err := f.Advance(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			return recorded, polls
		}
		sessions, err := c.Sessions(within(t))
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		polls = append(polls, sessions)
	}
}

func clientRecordings(t *testing.T, id string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(recordings, "*", id, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no %s recordings: %v", id, err)
	}
	return files
}

// playing are the ids of the sessions and items seen playing.
func playing(polls [][]jellyfin.Session) (sessions, items []string) {
	for _, poll := range polls {
		for _, s := range poll {
			if s.NowPlayingItem != nil {
				sessions = append(sessions, s.ID)
				items = append(items, s.NowPlayingItem.ID)
			}
		}
	}
	slices.Sort(sessions)
	slices.Sort(items)
	return slices.Compact(sessions), slices.Compact(items)
}

func routes(recorded timeline, route string) (n int) {
	for _, r := range recorded.Reports {
		if r.Route == route {
			n++
		}
	}
	return n
}

// V2: changing tracks in the web client is neither a new session nor a new play.
func TestRecordedClients_TrackChangesAreOnePlay(t *testing.T) {
	for _, file := range clientRecordings(t, "v2") {
		recorded, polls := replay(t, file)

		sessions, items := playing(polls)
		methods, audio := map[jellyfin.PlayMethod]bool{}, map[int]bool{}
		first, last, gaps := -1, -1, 0
		for i, poll := range polls {
			at := slices.IndexFunc(poll, func(s jellyfin.Session) bool { return s.NowPlayingItem != nil })
			if at < 0 {
				continue
			}
			if first < 0 {
				first = i
			} else {
				gaps += i - last - 1
			}
			last = i
			methods[poll[at].PlayState.PlayMethod] = true
			if index := poll[at].PlayState.AudioStreamIndex; index != nil {
				audio[*index] = true
			}
		}

		if len(sessions) != 1 || len(items) != 1 || gaps != 0 || len(methods) < 2 || len(audio) < 2 {
			t.Errorf("%s: sessions %v items %v gaps %d methods %v audio %v", file, sessions, items, gaps, methods, audio)
		}
		if routes(recorded, "Playing") != 1 || routes(recorded, "Playing/Stopped") != 1 {
			t.Errorf("%s: %d starts, %d stops", file, routes(recorded, "Playing"), routes(recorded, "Playing/Stopped"))
		}
	}
}

// V7: a live channel is an item with a programme and no runtime of its own.
func TestRecordedClients_LiveTVShape(t *testing.T) {
	for _, file := range clientRecordings(t, "v7") {
		_, polls := replay(t, file)

		found := false
		for _, poll := range polls {
			for _, s := range poll {
				if item := s.NowPlayingItem; item != nil {
					found = true
					if item.Type != "TvChannel" || item.RunTimeTicks != 0 || item.CurrentProgram == nil ||
						item.CurrentProgram.RunTimeTicks == 0 || s.PlayState.LiveStreamID == "" {
						t.Fatalf("%s: %+v %+v", file, item, s.PlayState)
					}
				}
			}
		}
		if !found {
			t.Errorf("%s: nothing played", file)
		}
	}
}

// V9: a SyncPlay group is one ordinary session per member.
func TestRecordedClients_SyncPlayIsOneSessionPerMember(t *testing.T) {
	for _, file := range clientRecordings(t, "v9") {
		_, polls := replay(t, file)

		together := slices.ContainsFunc(polls, func(poll []jellyfin.Session) bool {
			var members []jellyfin.Session
			for _, s := range poll {
				if s.NowPlayingItem != nil {
					members = append(members, s)
				}
			}
			return len(members) == 2 && members[0].UserID != members[1].UserID &&
				members[0].DeviceID != members[1].DeviceID && members[0].NowPlayingItem.ID == members[1].NowPlayingItem.ID
		})
		if !together {
			t.Errorf("%s: never two members playing the item", file)
		}
	}
}
