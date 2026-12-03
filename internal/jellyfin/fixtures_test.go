package jellyfin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

const recordings = "testdata/jellyfin"

// recorded maps the data routes to their files, as the recorder names them.
var recorded = map[string]string{
	"GET /System/Info/Public":           "get-system-info-public.200.json",
	"GET /System/Info":                  "get-system-info.200.json",
	"GET /System/Configuration":         "get-system-configuration.200.json",
	"GET /System/Configuration/network": "get-system-configuration-network.200.json",
	"GET /Sessions":                     "get-sessions.200.json",
	"GET /Users":                        "get-users.200.json",
	"GET /Library/VirtualFolders":       "get-library-virtualfolders.200.json",
	"GET /Items":                        "get-items.200.json",
	"GET /Items/{id}/Ancestors":         "get-items-id-ancestors.200.json",
}

func load(t *testing.T, version, file string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(recordings, version, file)) // #nosec G304 -- committed fixtures
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// replay is a fake serving what a real server of the version said.
func replay(t *testing.T, version string) (*jellyfin.Client, *fake.Fake) {
	t.Helper()
	c, f, _ := setup(t, fake.Options{}, "")
	for route, file := range recorded {
		f.SetDocument(route, load(t, version, file))
	}
	return c, f
}

func versions(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(recordings)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, e := range entries {
		found = append(found, e.Name())
	}
	return found
}

func TestDecode_FixturesForEachVersion(t *testing.T) {
	var lines []jellyfin.Version
	for _, version := range versions(t) {
		parsed, err := jellyfin.ParseVersion(version)
		if err != nil {
			t.Fatalf("%s: %v", version, err)
		}
		lines = append(lines, jellyfin.Version{Major: parsed.Major, Minor: parsed.Minor})
		t.Run(version, func(t *testing.T) {
			c, f := replay(t, version)
			checkRecordedServer(t, c, version)
			checkRecordedCatalogue(t, c)
			checkRecordedSessions(t, c)
			checkRecordedMessages(t, c, f, version)
		})
	}
	for _, want := range []jellyfin.Version{{Major: 10, Minor: 10}, {Major: 10, Minor: 11}, {Major: 12}, {Major: 12, Minor: 4}} {
		if !slices.Contains(lines, want) {
			t.Errorf("no recording of %d.%d", want.Major, want.Minor)
		}
	}
}

func checkRecordedServer(t *testing.T, c *jellyfin.Client, version string) {
	t.Helper()
	ctx := within(t)
	public, errPublic := c.PublicInfo(ctx)
	_, errInfo := c.Info(ctx)
	thresholds, errThresholds := c.Configuration(ctx)
	_, errNetwork := c.Network(ctx)
	if errPublic != nil || errInfo != nil || errThresholds != nil || errNetwork != nil {
		t.Fatal(errPublic, errInfo, errThresholds, errNetwork)
	}
	if public.Version != version || thresholds.MaxResumePct != 90 {
		t.Errorf("%+v %+v", public, thresholds)
	}
}

func checkRecordedCatalogue(t *testing.T, c *jellyfin.Client) {
	t.Helper()
	ctx := within(t)
	users, errUsers := c.Users(ctx)
	libraries, errLibraries := c.Libraries(ctx)
	items, errItems := c.Items(ctx, jellyfin.ItemsQuery{})
	above, errAbove := c.Ancestors(ctx, "00000000000000000000000000000001")
	if errUsers != nil || errLibraries != nil || errItems != nil || errAbove != nil {
		t.Fatal(errUsers, errLibraries, errItems, errAbove)
	}
	episode := slices.IndexFunc(items, func(i jellyfin.Item) bool { return i.Type == "Episode" })
	if len(users) != 3 || len(libraries) != 3 || len(above) == 0 || episode < 0 || items[episode].SeriesID == "" ||
		len(items[episode].MediaSources) == 0 || items[episode].DateCreated.IsZero() {
		t.Errorf("%d users, %d libraries, %d ancestors, items %+v", len(users), len(libraries), len(above), items)
	}
}

func checkRecordedSessions(t *testing.T, c *jellyfin.Client) {
	t.Helper()
	sessions, err := c.Sessions(within(t))
	if err != nil {
		t.Fatal(err)
	}
	playing, transcoding := 0, 0
	for _, s := range sessions {
		if s.NowPlayingItem != nil && s.NowPlayingItem.RunTimeTicks > 0 && s.PlayState.MediaSourceID != "" {
			playing++
		}
		if s.TranscodingInfo != nil && s.TranscodingInfo.VideoCodec != "" && s.PlayState.PlayMethod == "Transcode" {
			transcoding++
		}
	}
	if playing != 2 || transcoding != 1 {
		t.Errorf("%d playing, %d transcoding of %+v", playing, transcoding, sessions)
	}
}

// checkRecordedMessages sends each recorded message to a subscriber. A 10.10
// server sends an API key no Sessions message, so its recording holds none.
func checkRecordedMessages(t *testing.T, c *jellyfin.Client, f *fake.Fake, version string) {
	t.Helper()
	var messages []json.RawMessage
	if err := json.Unmarshal(load(t, version, "websocket.json"), &messages); err != nil {
		t.Fatal(err)
	}
	s, err := c.Subscribe(within(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	next(t, s) // the fake's own first snapshot

	snapshots := 0
	for _, message := range messages {
		var kind struct{ MessageType string }
		if err := json.Unmarshal(message, &kind); err != nil {
			t.Fatal(err)
		}
		if kind.MessageType != jellyfin.MessageSessions {
			continue
		}
		if err := f.Send(t.Context(), message); err != nil {
			t.Fatal(err)
		}
		if event := next(t, s); len(event.Sessions) > 0 {
			snapshots++
		}
	}
	parsed, _ := jellyfin.ParseVersion(version)
	if (snapshots > 0) != parsed.AtLeast(10, 11) {
		t.Errorf("%d recorded snapshots", snapshots)
	}
}
