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

// replayClient returns what Tallyfin's client reads when the fake plays a recording.
func replayClient(t *testing.T, file string) (recorded timeline, polls [][]jellyfin.Session) {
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

// seenPlaying are the ids of the sessions and items seen playing.
func seenPlaying(polls [][]jellyfin.Session) (sessions, items []string) {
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

// course is what one playing session showed over a recording.
type course struct {
	gaps             int // polls between the first and last with nothing playing
	methods          map[jellyfin.PlayMethod]bool
	audio            []int
	subtitleVariants map[int]bool
}

func courseOf(polls [][]jellyfin.Session) course {
	c := course{methods: map[jellyfin.PlayMethod]bool{}, subtitleVariants: map[int]bool{}}
	last, idle := -1, 0
	for _, poll := range polls {
		at := slices.IndexFunc(poll, func(s jellyfin.Session) bool { return s.NowPlayingItem != nil })
		if at < 0 {
			idle++
			continue
		}
		if last >= 0 {
			c.gaps += idle
		}
		last, idle = at, 0
		c.add(poll[at].PlayState)
	}
	return c
}

func (c *course) add(state jellyfin.PlayState) {
	c.methods[state.PlayMethod] = true
	if state.AudioStreamIndex != nil {
		c.audio = append(c.audio, *state.AudioStreamIndex)
	}
	if state.SubtitleStreamIndex != nil {
		c.subtitleVariants[*state.SubtitleStreamIndex] = true
	}
}

// V2: changing tracks in the web client is neither a new session nor a new play.
func TestRecordedClients_TrackChangesAreOnePlay(t *testing.T) {
	for _, file := range clientRecordings(t, "v2") {
		recorded, polls := replayClient(t, file)

		sessions, items := seenPlaying(polls)
		seen := courseOf(polls)

		if len(sessions) != 1 || len(items) != 1 || seen.gaps != 0 {
			t.Errorf("%s: sessions %v items %v gaps %d", file, sessions, items, seen.gaps)
		}
		// Direct and transcoded, both audio tracks and back, and German, English
		// and no subtitles.
		if len(seen.methods) < 2 || len(slices.Compact(slices.Clone(seen.audio))) != 3 || len(seen.subtitleVariants) != 3 {
			t.Errorf("%s: methods %v audio %v subtitles %v", file, seen.methods, seen.audio, seen.subtitleVariants)
		}
		if routes(recorded, "Playing") != 1 || routes(recorded, "Playing/Stopped") != 1 {
			t.Errorf("%s: %d starts, %d stops", file, routes(recorded, "Playing"), routes(recorded, "Playing/Stopped"))
		}
	}
}

// V7: a live channel is an item with a programme and no runtime of its own.
func TestRecordedClients_LiveTVShape(t *testing.T) {
	for _, file := range clientRecordings(t, "v7") {
		_, polls := replayClient(t, file)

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
		_, polls := replayClient(t, file)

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
