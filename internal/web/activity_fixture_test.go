package web_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/live"
)

var update = flag.Bool("update", false, "rewrite the web app's activity fixture")

const webFixture = "../../web/src/test/fixtures/activity.json"

// recorded is one open play for each item type and play method the recordings
// of M1.1 have, as the play rules read them.
func recorded(t *testing.T) []ingest.Activity {
	t.Helper()
	files, err := filepath.Glob("../jellyfin/testdata/jellyfin/*/*/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no recordings: %v", err)
	}
	slices.Sort(files)
	settings := play.DefaultSettings()
	n := 0
	settings.NewID = func() string { n++; return "play-" + strconv.Itoa(n) }
	seen := map[string]bool{}
	var out []ingest.Activity
	for _, file := range files {
		for _, session := range recordedSessions(t, file) {
			item := session.NowPlayingItem
			if item == nil {
				continue
			}
			state, _ := play.Apply(play.State{}, play.Snapshot{Sessions: ingest.Observe([]jellyfin.Session{session})},
				time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC), settings)
			if len(state.Open) != 1 {
				continue
			}
			kind := item.Type + " " + state.Open[0].Segment.PlayMethod
			if !seen[kind] {
				seen[kind] = true
				out = append(out, ingest.Activity{Server: 1, Play: state.Open[0], Description: ingest.Describe(session)})
			}
		}
	}
	return out
}

// recordedSessions reads a recording: one list of sessions, or a series of
// them. A file that is neither holds none.
func recordedSessions(t *testing.T, file string) []jellyfin.Session {
	t.Helper()
	body, err := os.ReadFile(file) // #nosec G304 -- committed fixtures
	if err != nil {
		t.Fatal(err)
	}
	var series struct {
		Items []struct{ Sessions json.RawMessage }
	}
	lists := []json.RawMessage{body}
	if json.Unmarshal(body, &series) == nil {
		for _, item := range series.Items {
			lists = append(lists, item.Sessions)
		}
	}
	var out []jellyfin.Session
	for _, list := range lists {
		if sessions, err := jellyfin.DecodeSessions(list); err == nil {
			out = append(out, sessions...)
		}
	}
	return out
}

// The web app's component tests read this file, so they see what the API says
// of recorded sessions. `go test ./internal/web -run WebFixture -update`.
func TestActivity_WebFixtureIsWhatTheAPIAnswers(t *testing.T) {
	d := deps()
	d.Activity, d.Broker = &activityPort{open: recorded(t)}, live.New(1, 1)
	w := newWorld(t, d)

	got := w.as("admin", http.MethodGet, "/api/v1/activity")

	conforms(t, spec(t), http.MethodGet, "/api/v1/activity", got)
	var want bytes.Buffer
	if got.Code != http.StatusOK || json.Indent(&want, bytes.TrimSpace(got.Body.Bytes()), "", "  ") != nil {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	want.WriteByte('\n')
	if *update {
		if err := os.WriteFile(webFixture, want.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.ReadFile(webFixture)
	if err != nil || !bytes.Equal(held, want.Bytes()) {
		t.Errorf("%s is not what the API answers (%v); run with -update", webFixture, err)
	}
}
