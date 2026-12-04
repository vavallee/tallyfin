//go:build integration

package jellyfinit

// V2, V7 and V9 of docs/ROADMAP.md section 3.3: what the server shows while its
// own web client is driven in a browser (docs/fixtures.md). Run only when
// TALLYFIN_IT_WEB=1, because it needs docker, a browser image and the npm
// registry, and adds media to the server.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// playwright is the browser image; its tag is the playwright-core version of
// web/package.json.
const playwright = "mcr.microsoft.com/playwright:v1.63.0-noble@sha256:eff16c30e6f3f4af0a03fa4b706120d5e9b0891c344a27d64559aff5900a4a27"

const webClient = "Jellyfin Web"

type webSession map[string]any

// text reads a string at a path of object keys.
func (s webSession) text(path ...string) string {
	var value any = map[string]any(s)
	for _, key := range path {
		object, _ := value.(map[string]any)
		value = object[key]
	}
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

type snapshot struct {
	At       int64
	Action   string
	Sessions []webSession
}

type timeline struct {
	Items   []snapshot
	Reports []map[string]any
}

// state is what a snapshot is kept for changing: everything but the clock and
// the position.
func state(sessions []webSession) string {
	var out []string
	for _, s := range sessions {
		line := []string{s.text("Id"), s.text("UserId"), s.text("NowPlayingItem", "Id")}
		for _, key := range []string{"IsPaused", "PlayMethod", "AudioStreamIndex", "SubtitleStreamIndex", "MediaSourceId", "LiveStreamId"} {
			line = append(line, s.text("PlayState", key))
		}
		out = append(out, strings.Join(line, " "))
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// webSessions are the browser's sessions now, without the parts that are large
// and that Tallyfin does not read.
func webSessions(ctx context.Context) ([]webSession, error) {
	var all []webSession
	if err := shared.call(ctx, http.MethodGet, "/Sessions", shared.keyAuth(), nil, &all); err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(s webSession) bool { return s.text("Client") != webClient })
	for _, s := range all {
		delete(s, "Capabilities")
		delete(s, "NowPlayingQueueFullItems")
	}
	slices.SortFunc(all, func(a, b webSession) int { return strings.Compare(a.text("UserName"), b.text("UserName")) })
	return all, nil
}

// line is one line of web/record.mjs.
type line struct {
	Action string
	Report map[string]any
}

// browser runs a scenario and returns its lines as they are printed; the
// channel closes when it ends, and then done gives its error.
func browser(ctx context.Context, t *testing.T, scenario, itemID string) (<-chan line, func() error) {
	t.Helper()
	dir, err := filepath.Abs("web")
	if err != nil {
		t.Fatal(err)
	}
	// The browser shares the server's network, so the client is at the address
	// the server is at.
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--init", "--ipc=host", "--network", "container:"+container, //nolint:gosec // G204: the test's own arguments
		"-v", dir+":/src:ro", "-e", "npm_config_update_notifier=false", playwright, "sh", "-c",
		`cp -r /src /tmp/web && cd /tmp/web && npm ci --silent --ignore-scripts --no-audit --no-fund && exec node record.mjs "$0" "$1"`,
		scenario, itemID)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var failure strings.Builder
	cmd.Stderr = &failure
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan line, 100)
	go func() {
		defer close(lines)
		for scanner := bufio.NewScanner(out); scanner.Scan(); {
			var l line
			if json.Unmarshal(scanner.Bytes(), &l) == nil {
				lines <- l
			}
		}
	}()
	return lines, func() error {
		if err := cmd.Wait(); err != nil {
			return fmt.Errorf("%w: %.2000s", err, failure.String())
		}
		return nil
	}
}

// drive records the server's sessions while the browser runs a scenario.
func drive(t *testing.T, scenario, itemID string) timeline {
	t.Helper()
	ctx := within(t, 5*time.Minute)
	lines, wait := browser(ctx, t, scenario, itemID)
	var out timeline
	var action, last string
	var started, kept time.Time
	poll := time.NewTicker(200 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case l, open := <-lines:
			switch {
			case !open:
				if err := wait(); err != nil {
					t.Fatalf("%s: %v", scenario, err)
				}
				return out
			case l.Action != "":
				if started.IsZero() {
					started = time.Now()
				}
				action = l.Action
			case l.Report != nil:
				l.Report["At"] = time.Since(started).Milliseconds()
				out.Reports = append(out.Reports, l.Report)
			}
		case <-poll.C:
			if started.IsZero() {
				continue
			}
			sessions, err := webSessions(ctx)
			if err != nil {
				t.Fatal(err)
			}
			// Each change, and often enough to show the position moving.
			if now := state(sessions); now != last || time.Since(kept) > 4*time.Second {
				last, kept = now, time.Now()
				out.Items = append(out.Items, snapshot{time.Since(started).Milliseconds(), action, sessions})
			}
		}
	}
}

func (r timeline) keep(t *testing.T, id, name string) {
	t.Helper()
	body, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	record(t, id).keep(name, http.StatusOK, body)
}

// playing are the distinct values at a path over every session that plays.
func (r timeline) playing(path ...string) []string {
	var found []string
	for _, s := range r.Items {
		for _, session := range s.Sessions {
			if session.text("NowPlayingItem", "Id") != "" {
				found = append(found, session.text(path...))
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

func (r timeline) reported(route string) (n int) {
	for _, report := range r.Reports {
		if report["Route"] == route {
			n++
		}
	}
	return n
}

// addMovie adds the library the browser plays from and returns its one item.
func addMovie(t *testing.T) string {
	t.Helper()
	script, err := os.ReadFile("client-media.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "docker", "exec", "-i", container, "sh", "-s")
	cmd.Stdin = strings.NewReader(string(script))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("media: %v: %s", err, out)
	}
	query := url.Values{"name": {"Synthetic clients"}, "collectionType": {"movies"}, "paths": {"/media/clients"}, "refreshLibrary": {"true"}}
	if err := shared.call(t.Context(), http.MethodPost, "/Library/VirtualFolders?"+query.Encode(), shared.admin, noFetchers(), nil); err != nil {
		t.Fatal(err)
	}
	var id string
	err = poll(within(t, time.Minute), "the client media", func() (bool, error) {
		var page struct {
			Items []struct {
				ID           string `json:"Id"`
				Name         string
				MediaStreams []any
			}
		}
		err := shared.call(t.Context(), http.MethodGet, "/Items?recursive=true&includeItemTypes=Movie&fields=MediaStreams", shared.admin, nil, &page)
		for _, i := range page.Items {
			if strings.HasPrefix(i.Name, "Synthetic Tracks") && len(i.MediaStreams) == 5 {
				id = i.ID
			}
		}
		return id != "", err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// addChannel adds a tuner whose one channel is the server's own stream of the
// item, with a guide, and returns the channel.
func addChannel(t *testing.T, itemID string) string {
	t.Helper()
	now := time.Now().UTC()
	at := func(d time.Duration) string { return now.Add(d).Format("20060102150405 +0000") }
	guide := `<?xml version="1.0" encoding="UTF-8"?><tv><channel id="synthetic.tv"><display-name>Synthetic Channel</display-name></channel>` +
		`<programme start="` + at(-time.Hour) + `" stop="` + at(3*time.Hour) + `" channel="synthetic.tv"><title>Synthetic Programme</title></programme></tv>`
	// A tuner takes only HTTP addresses, and its player has no other credential.
	list := "#EXTM3U\n" + `#EXTINF:-1 tvg-id="synthetic.tv" tvg-chno="1",Synthetic Channel` + "\n" +
		"http://127.0.0.1:8096/Videos/" + itemID + "/stream.webm?static=true&ApiKey=" + shared.apiKey + "\n"
	for name, content := range map[string]string{"guide.xml": guide, "tv.m3u": list} {
		cmd := exec.CommandContext(t.Context(), "docker", "exec", "-i", container, "sh", "-c", "cat > /media/tv/"+name) //nolint:gosec // G204: fixed names
		cmd.Stdin = strings.NewReader(content)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", name, err, out)
		}
	}
	var tasks []struct {
		ID  string `json:"Id"`
		Key string
	}
	err := shared.call(t.Context(), http.MethodPost, "/LiveTv/TunerHosts", shared.admin, map[string]any{"Type": "m3u", "Url": "/media/tv/tv.m3u"}, nil)
	if err == nil {
		err = shared.call(t.Context(), http.MethodPost, "/LiveTv/ListingProviders", shared.admin,
			map[string]any{"Type": "xmltv", "Path": "/media/tv/guide.xml", "EnableAllTuners": true}, nil)
	}
	if err == nil {
		err = shared.call(t.Context(), http.MethodGet, "/ScheduledTasks", shared.admin, nil, &tasks)
	}
	for _, task := range tasks {
		if task.Key == "RefreshGuide" {
			err = shared.call(t.Context(), http.MethodPost, "/ScheduledTasks/Running/"+task.ID, shared.admin, nil, nil)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	var id string
	err = poll(within(t, 2*time.Minute), "the channel and its guide", func() (bool, error) {
		var page struct {
			Items []struct {
				ID             string `json:"Id"`
				CurrentProgram *struct{ Name string }
			}
		}
		err := shared.call(t.Context(), http.MethodGet, "/LiveTv/Channels?addCurrentProgram=true", shared.admin, nil, &page)
		if len(page.Items) == 1 && page.Items[0].CurrentProgram != nil {
			id = page.Items[0].ID
		}
		return id != "", err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestIntegration_WebClient(t *testing.T) {
	if os.Getenv("TALLYFIN_IT_WEB") != "1" {
		t.Skip("set TALLYFIN_IT_WEB=1 to drive the web client")
	}
	movie := addMovie(t)

	t.Run("V2_TrackChanges", func(t *testing.T) {
		r := drive(t, "tracks", movie)
		r.keep(t, "v2", "tracks")

		sessions, items := r.playing("Id"), r.playing("NowPlayingItem", "Id")
		methods, audio := r.playing("PlayState", "PlayMethod"), r.playing("PlayState", "AudioStreamIndex")
		// German, English and off.
		subtitles := r.playing("PlayState", "SubtitleStreamIndex")
		if len(sessions) != 1 || len(items) != 1 || len(methods) < 2 || len(audio) < 2 || len(subtitles) != 3 {
			t.Errorf("sessions %v items %v methods %v audio %v subtitles %v", sessions, items, methods, audio, subtitles)
		}
		if r.reported("Playing") != 1 || r.reported("Playing/Stopped") != 1 {
			t.Errorf("%d starts, %d stops", r.reported("Playing"), r.reported("Playing/Stopped"))
		}
	})

	t.Run("V9_SyncPlay", func(t *testing.T) {
		r := drive(t, "syncplay", movie)
		r.keep(t, "v9", "syncplay")

		if users, devices := r.playing("UserId"), r.playing("DeviceId"); len(users) != 2 || len(devices) != 2 {
			t.Errorf("users %v devices %v", users, devices)
		}
		if r.reported("Playing") != 2 {
			t.Errorf("%d starts", r.reported("Playing"))
		}
	})

	t.Run("V7_LiveTV", func(t *testing.T) {
		r := drive(t, "livetv", addChannel(t, movie))
		r.keep(t, "v7", "livetv")

		kinds, programmes := r.playing("NowPlayingItem", "Type"), r.playing("NowPlayingItem", "CurrentProgram", "Name")
		if !slices.Equal(kinds, []string{"TvChannel"}) || !slices.Equal(programmes, []string{"Synthetic Programme"}) {
			t.Errorf("types %v programmes %v", kinds, programmes)
		}
	})
}
