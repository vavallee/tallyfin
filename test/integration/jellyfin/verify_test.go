//go:build integration

package jellyfinit

// The behaviours of docs/ROADMAP.md section 3.3, asserted against the server on
// every run and written as fixtures when TALLYFIN_IT_RECORD names a directory.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
)

const (
	trailerSuffix  = "-trailer"
	makingOf       = "Synthetic Making Of"
	shortMovie     = "Synthetic Short (2022)"
	audiobook      = "Synthetic Audiobook"
	track          = "01 Synthetic Track"
	ticksPerSecond = int64(time.Second / 100)
)

// keyAuth is how Tallyfin authenticates.
func (s *server) keyAuth() string { return authorization("Tallyfin", "it-verify", s.apiKey) }

// behaviour collects one behaviour's fixtures. They are redacted and scanned on
// every run, and kept only when asked for.
type behaviour struct {
	t        *testing.T
	recorder *fixture.Recorder
}

func record(t *testing.T, id string) behaviour {
	t.Helper()
	var public struct{ Version string }
	if err := shared.call(t.Context(), http.MethodGet, "/System/Info/Public", "", nil, &public); err != nil {
		t.Fatal(err)
	}
	return recordAs(t, public.Version, id)
}

// recordAs is record for a server that cannot be asked its version.
func recordAs(t *testing.T, version, id string) behaviour {
	t.Helper()
	root := os.Getenv("TALLYFIN_IT_RECORD")
	if root == "" {
		root = t.TempDir()
	}
	recorder := fixture.NewRecorder(filepath.Join(root, version, id))
	t.Cleanup(func() {
		if _, err := recorder.Close(); err != nil {
			t.Errorf("fixtures: %v", err)
		}
	})
	return behaviour{t, recorder}
}

func (b behaviour) keep(name string, status int, body []byte) {
	b.t.Helper()
	if err := b.recorder.Response(name, status, body); err != nil {
		b.t.Fatalf("%s: %v", name, err)
	}
}

// get asks as Tallyfin, keeps the answer under name and reads it into out.
func (b behaviour) get(name, path string, out any) {
	b.t.Helper()
	resp, err := shared.send(b.t.Context(), http.MethodGet, path, shared.keyAuth(), nil)
	if err != nil {
		b.t.Fatal(err)
	}
	b.keep(name, resp.Status, resp.Body)
	if resp.Status != http.StatusOK {
		b.t.Fatalf("%s: status %d", path, resp.Status)
	}
	if out != nil {
		if err := json.Unmarshal(resp.Body, out); err != nil {
			b.t.Fatalf("%s: %v", path, err)
		}
	}
}

func (s *server) userID(t *testing.T, name string) string {
	t.Helper()
	signed, _, err := s.signIn(t.Context(), name, playerName, "it-id-"+name)
	if err != nil {
		t.Fatal(err)
	}
	return signed.User.ID
}

// extras are the local trailer and the other extra of the small movie.
func (s *server) extras(t *testing.T) (trailer, other item) {
	t.Helper()
	movie, user := s.item(t, smallMovie), s.userID(t, "alice")
	var trailers, features []item
	for path, out := range map[string]*[]item{"LocalTrailers": &trailers, "SpecialFeatures": &features} {
		address := fmt.Sprintf("/Items/%s/%s?userId=%s", movie.ID, path, user)
		if err := s.call(t.Context(), http.MethodGet, address, s.keyAuth(), nil, out); err != nil {
			t.Fatal(err)
		}
	}
	if len(trailers) != 1 || len(features) != 1 {
		t.Fatalf("trailers %+v, features %+v", trailers, features)
	}
	return trailers[0], features[0]
}

type playing struct {
	UserName       string
	NowPlayingItem *struct{ Type, ExtraType, Path string }
}

// V1: a playing extra says that it is one.
func TestIntegration_V1_NowPlayingItemNamesAnExtra(t *testing.T) {
	trailer, other := shared.extras(t)
	b := record(t, "v1")
	shared.play(t, "bob", trailer, "DirectPlay")
	shared.play(t, "carol", other, "DirectPlay")

	var sessions []playing
	ctx := within(t, 30*time.Second)
	err := poll(ctx, "both extras", func() (bool, error) {
		sessions = nil
		err := shared.call(ctx, http.MethodGet, "/Sessions?activeWithinSeconds=960", shared.keyAuth(), nil, &sessions)
		return len(extraTypes(sessions)) == 2, err
	})
	if err != nil {
		t.Fatalf("%v: %+v", err, sessions)
	}
	b.get("GET sessions playing extras", "/Sessions?activeWithinSeconds=960", nil)

	got := extraTypes(sessions)
	if got["bob"] != "Trailer Trailer" || got["carol"] != "Video BehindTheScenes" {
		t.Errorf("%+v", got)
	}
}

// extraTypes is "Type ExtraType" of what each user plays.
func extraTypes(sessions []playing) map[string]string {
	got := map[string]string{}
	for _, s := range sessions {
		if s.NowPlayingItem != nil && s.NowPlayingItem.ExtraType != "" {
			got[s.UserName] = s.NowPlayingItem.Type + " " + s.NowPlayingItem.ExtraType
		}
	}
	return got
}

// playedCase is one stop and what the server then said.
type playedCase struct {
	Configuration         jellyfin.Configuration
	Type                  string
	RunTimeTicks          int64
	PlayedAfterStart      bool
	PlaybackPositionTicks int64
	Played                bool
}

// boundaries are the stop positions on both sides of every limit of the rule.
func boundaries(kind string, runtime int64, c jellyfin.Configuration) []int64 {
	var at []int64
	if kind == "AudioBook" {
		first := int64(c.MinAudiobookResume) * 60 * ticksPerSecond
		last := runtime - int64(c.MaxAudiobookResume)*60*ticksPerSecond
		at = []int64{0, first - 1, first, last, last + 1, runtime - 1, runtime}
	} else {
		first := (int64(c.MinResumePct)*runtime + 99) / 100 // not below the minimum
		last := int64(c.MaxResumePct) * runtime / 100       // not above the maximum
		end := runtime - ticksPerSecond
		at = []int64{0, first - 1, first, runtime / 2, last, last + 1, end - 1, end, runtime}
	}
	at = slices.DeleteFunc(at, func(p int64) bool { return p < 0 || p > runtime })
	slices.Sort(at)
	return slices.Compact(at)
}

// stopAt plays the item from unplayed, stops at the position and reads the mark.
func (s *server) stopAt(t *testing.T, auth, user string, what item, position int64) (afterStart, played bool) {
	t.Helper()
	read := func() bool {
		var data struct{ Played bool }
		path := fmt.Sprintf("/UserItems/%s/UserData?userId=%s", what.ID, user)
		if err := s.call(t.Context(), http.MethodGet, path, s.keyAuth(), nil, &data); err != nil {
			t.Fatal(err)
		}
		return data.Played
	}
	report := map[string]any{
		"ItemId": what.ID, "MediaSourceId": what.ID, "PlayMethod": "DirectPlay", "PlaySessionId": "it-v3", "PositionTicks": 0,
	}
	call := func(method, path, auth string, in any) {
		if err := s.call(t.Context(), method, path, auth, in, nil); err != nil {
			t.Fatal(err)
		}
	}
	call(http.MethodDelete, fmt.Sprintf("/UserPlayedItems/%s?userId=%s", what.ID, user), s.keyAuth(), nil)
	call(http.MethodPost, "/Sessions/Playing", auth, report)
	afterStart = read()
	report["PositionTicks"] = position
	call(http.MethodPost, "/Sessions/Playing/Stopped", auth, report)
	return afterStart, read()
}

// configure changes the server's thresholds until the test ends.
func (s *server) configure(t *testing.T, path string, changes map[string]any) {
	t.Helper()
	current := map[string]any{}
	if err := s.call(t.Context(), http.MethodGet, path, s.admin, nil, &current); err != nil {
		t.Fatal(err)
	}
	before, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range changes {
		current[key] = value
	}
	if err := s.call(t.Context(), http.MethodPost, path, s.admin, current, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.call(context.Background(), http.MethodPost, path, s.admin, json.RawMessage(before), nil); err != nil {
			t.Errorf("restoring %s: %v", path, err)
		}
	})
}

// V3: what the server marks played, for domain/play to be compared with.
func TestIntegration_V3_PlayedMarkAtTheBoundaries(t *testing.T) {
	trailer, _ := shared.extras(t)
	subjects := []item{
		shared.item(t, smallMovie), shared.item(t, shortMovie), shared.item(t, audiobook), shared.item(t, track), trailer,
	}
	b := record(t, "v3")
	var cases []playedCase
	cases = append(cases, shared.playedCases(t, subjects)...)
	shared.configure(t, "/System/Configuration", map[string]any{
		"MinResumePct": 0, "MaxResumePct": 100, "MinResumeDurationSeconds": 0, "MinAudiobookResume": 1, "MaxAudiobookResume": 1,
	})
	cases = append(cases, shared.playedCases(t, subjects)...)

	body, err := json.Marshal(map[string]any{"Items": cases})
	if err != nil {
		t.Fatal(err)
	}
	b.keep("played", http.StatusOK, body)
	for _, c := range cases {
		// A track and a trailer cannot be resumed, so starting one marks it.
		if startMarks := c.Type == "Audio" || c.Type == "Trailer"; c.PlayedAfterStart != startMarks {
			t.Errorf("%s: played after the start = %v", c.Type, c.PlayedAfterStart)
		}
	}
}

func (s *server) playedCases(t *testing.T, subjects []item) []playedCase {
	t.Helper()
	var thresholds jellyfin.Configuration
	if err := s.call(t.Context(), http.MethodGet, "/System/Configuration", s.keyAuth(), nil, &thresholds); err != nil {
		t.Fatal(err)
	}
	signed, auth, err := s.signIn(t.Context(), "bob", playerName, "it-v3")
	if err != nil {
		t.Fatal(err)
	}
	var cases []playedCase
	for _, what := range subjects {
		for _, position := range boundaries(what.Type, what.RunTimeTicks, thresholds) {
			c := playedCase{Configuration: thresholds, Type: what.Type, RunTimeTicks: what.RunTimeTicks, PlaybackPositionTicks: position}
			c.PlayedAfterStart, c.Played = s.stopAt(t, auth, signed.User.ID, what, position)
			cases = append(cases, c)
		}
	}
	return cases
}

// V4: the shape of the network settings.
func TestIntegration_V4_NetworkConfiguration(t *testing.T) {
	b := record(t, "v4")
	shared.configure(t, "/System/Configuration/network", map[string]any{
		"LocalNetworkSubnets": []string{"192.0.2.0/24", "2001:db8::/32"}, "KnownProxies": []string{"192.0.2.1"},
	})
	var got jellyfin.Network

	b.get("GET system configuration network", "/System/Configuration/network", &got)

	if len(got.LocalNetworkSubnets) != 2 || len(got.KnownProxies) != 1 {
		t.Errorf("%+v", got)
	}
}

type activity struct {
	Type string
	Date time.Time
}

type activityPage struct {
	Items                        []activity
	TotalRecordCount, StartIndex int
}

// V5: the activity log's query parameters, and whether an API key may subscribe
// to it.
func TestIntegration_V5_ActivityLog(t *testing.T) {
	b := record(t, "v5")
	shared.play(t, "bob", shared.item(t, smallMovie), "DirectPlay")
	page := func(name string, query url.Values) activityPage {
		var got activityPage
		b.get(name, "/System/ActivityLog/Entries?"+query.Encode(), &got)
		return got
	}

	all := page("entries", url.Values{"limit": {"500"}})
	withUser := page("entries with a user", url.Values{"limit": {"500"}, "hasUserId": {"true"}})
	without := page("entries without a user", url.Values{"limit": {"500"}, "hasUserId": {"false"}})
	future := page("entries from the future", url.Values{"minDate": {time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)}})
	second := page("entries second page", url.Values{"startIndex": {"2"}, "limit": {"2"}})

	if len(all.Items) < 5 || len(withUser.Items)+len(without.Items) != len(all.Items) || len(future.Items) != 0 ||
		len(second.Items) != 2 || second.StartIndex != 2 || second.TotalRecordCount != all.TotalRecordCount {
		t.Errorf("all %d, with %d, without %d, future %d, second %d at %d", len(all.Items), len(withUser.Items),
			len(without.Items), len(future.Items), len(second.Items), second.StartIndex)
	}
	if !slices.IsSortedFunc(all.Items, func(a, b activity) int { return b.Date.Compare(a.Date) }) {
		t.Error("not newest first")
	}
	b.subscribeToActivity()
}

// subscribeToActivity keeps what the websocket says after a sign-in. The push
// carries an empty list: it only says that something was logged.
func (b behaviour) subscribeToActivity() {
	t := b.t
	t.Helper()
	manager := shared.manager(t, shared.apiKey)
	ctx := within(t, 20*time.Second)
	socket, err := manager.Dial(ctx, 1, outbound.Request{Path: "/socket"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = socket.Close() }()
	if err := socket.Write(ctx, []byte(`{"MessageType":"ActivityLogEntryStart","Data":"0,500"}`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	shared.userID(t, "carol") // a sign-in is logged
	reading, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		data, err := socket.Read(reading)
		if err != nil {
			t.Fatalf("no activity entry was pushed to an API key: %v", err)
		}
		var message struct {
			MessageType string
			Data        json.RawMessage
		}
		if json.Unmarshal(data, &message) == nil && message.MessageType == "ActivityLogEntry" {
			if string(message.Data) != "[]" {
				t.Errorf("the push carries entries now: %.100s", message.Data)
			}
			if err := b.recorder.Message(data); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
}

// V6: the device list carries no access token.
func TestIntegration_V6_DevicesCarryNoToken(t *testing.T) {
	b := record(t, "v6")
	var got struct {
		Items []struct{ AccessToken string }
	}

	b.get("GET devices", "/Devices", &got)

	if len(got.Items) == 0 {
		t.Fatal("no device")
	}
	for _, d := range got.Items {
		if d.AccessToken != "" {
			t.Error("a device carries its access token")
		}
	}
}

type folder struct {
	ID   string `json:"Id"`
	Type string
}

// V10: only ancestors asked for a user name the library.
func TestIntegration_V10_LibraryOfAnItem(t *testing.T) {
	trailer, _ := shared.extras(t)
	user := shared.userID(t, "alice")
	b := record(t, "v10")
	var libraries []jellyfin.Library
	b.get("GET library virtualfolders", "/Library/VirtualFolders", &libraries)
	library := func(name, path string) string {
		var above []folder
		b.get(name, path, &above)
		for _, f := range above {
			if slices.ContainsFunc(libraries, func(l jellyfin.Library) bool { return l.ItemID == f.ID }) {
				return f.Type
			}
		}
		return ""
	}

	for _, name := range []string{smallMovie, "Synthetic Show S01E01", track, audiobook} {
		what := shared.item(t, name)
		if got := library("ancestors of "+what.Type, fmt.Sprintf("/Items/%s/Ancestors?userId=%s", what.ID, user)); got != "CollectionFolder" {
			t.Errorf("%s: library %q", name, got)
		}
	}
	movie := shared.item(t, smallMovie)
	if got := library("ancestors without a user", fmt.Sprintf("/Items/%s/Ancestors", movie.ID)); got != "" {
		t.Errorf("without a user the library is there: %q", got)
	}
	if got := library("ancestors of an extra", fmt.Sprintf("/Items/%s/Ancestors?userId=%s", trailer.ID, user)); got != "" {
		t.Errorf("an extra has a library: %q", got)
	}
}
