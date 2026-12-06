package ingest_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

func recordings(t *testing.T, id string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "jellyfin", "testdata", "jellyfin", "*", id, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no %s recordings: %v", id, err)
	}
	return files
}

func read(t *testing.T, file string, into any) {
	t.Helper()
	body, err := os.ReadFile(file) // #nosec G304 -- committed fixtures
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, into); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
}

func decode(t *testing.T, raw json.RawMessage) []jellyfin.Session {
	t.Helper()
	sessions, err := jellyfin.DecodeSessions(raw)
	if err != nil {
		t.Fatal(err)
	}
	return sessions
}

// replay applies a recording of a client to the play rules.
func replay(t *testing.T, file string) (play.State, map[play.EventKind][]play.Instance) {
	t.Helper()
	state, all := replayEvents(t, file)
	events := map[play.EventKind][]play.Instance{}
	for _, e := range all {
		events[e.Kind] = append(events[e.Kind], e.Play)
	}
	return state, events
}

func replayEvents(t *testing.T, file string) (play.State, []play.Event) {
	t.Helper()
	var recorded struct {
		Items []struct {
			At       int64
			Sessions json.RawMessage
		}
	}
	read(t, file, &recorded)
	settings := play.DefaultSettings()
	n := 0
	settings.NewID = func() string { n++; return strconv.Itoa(n) }
	var state play.State
	var events []play.Event
	for _, item := range recorded.Items {
		at := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC).Add(time.Duration(item.At) * time.Millisecond)
		next, changed := play.Apply(state, play.Snapshot{Sessions: ingest.Observe(decode(t, item.Sessions))}, at, settings)
		state = next
		events = append(events, changed...)
	}
	return state, events
}

// V2, L4, L13: changing audio and subtitle tracks in the web client is one play.
func TestRecordings_TrackChangesAreOnePlay(t *testing.T) {
	for _, file := range recordings(t, "v2") {
		state, events := replay(t, file)

		if len(events[play.Opened]) != 1 || len(events[play.Closed]) != 1 || len(events[play.Rejoined]) != 0 ||
			events[play.Closed][0].EndReason != play.Stopped || len(state.Open) != 0 {
			t.Errorf("%s: %+v", file, events)
		}
	}
}

// V9: a SyncPlay group is one play per member.
func TestRecordings_SyncPlayIsOnePlayPerMember(t *testing.T) {
	for _, file := range recordings(t, "v9") {
		state, events := replay(t, file)

		opened := events[play.Opened]
		if len(opened) != 2 || opened[0].UserID == opened[1].UserID || opened[0].ItemID != opened[1].ItemID ||
			len(events[play.Closed]) != 2 || len(state.Open) != 0 {
			t.Errorf("%s: %+v", file, events)
		}
	}
}

// V1, L2: what a server shows for a local trailer or extra is not recorded.
func TestRecordings_ExtrasAreNotRecorded(t *testing.T) {
	for _, file := range recordings(t, "v1") {
		var raw json.RawMessage
		read(t, file, &raw)
		var extras []jellyfin.Session
		for _, session := range decode(t, raw) {
			if session.NowPlayingItem != nil {
				extras = append(extras, session)
			}
		}
		settings := play.DefaultSettings()
		settings.NewID = func() string { return "p" }

		_, events := play.Apply(play.State{}, play.Snapshot{Sessions: ingest.Observe(extras)},
			time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC), settings)

		if len(extras) == 0 || len(events) != 0 {
			t.Errorf("%s: %d extras, recorded %+v", file, len(extras), events)
		}
	}
}

// V2, L15: the web client's track changes are segments of one play.
func TestRecordings_TrackChangesAreSegments(t *testing.T) {
	for _, file := range recordings(t, "v2") {
		_, events := replayEvents(t, file)

		causes := map[play.ChangeCause]int{}
		announced := 0
		for _, e := range events {
			if e.Kind == play.Restreamed {
				causes[e.Change.Cause]++
				if e.Change.DecisionChanged {
					announced++
				}
			}
		}
		// Audio to German and back; subtitles to German and off.
		if causes[play.CauseAudio] != 2 || causes[play.CauseSubtitle] != 2 || announced == 0 {
			t.Errorf("%s: %v, %d announced", file, causes, announced)
		}
	}
}

// V7: a live play knows its channel and programme.
func TestRecordings_LiveTVFields(t *testing.T) {
	for _, file := range recordings(t, "v7") {
		_, events := replay(t, file)

		opened := events[play.Opened]
		if len(opened) == 0 || opened[0].Live == nil || opened[0].Live.Channel == "" || opened[0].Live.Number == "" ||
			opened[0].Live.Program == nil || opened[0].Live.Program.Title == "" || !opened[0].Live.Program.End.After(opened[0].Live.Program.Start) {
			t.Errorf("%s: %+v", file, opened)
		}
	}
}
