package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/live"
)

func ref[T any](v T) *T { return &v }

// detailed is a transcoded play with every field a card shows.
func detailed() ingest.Activity {
	a := activity(1, "p-a", "a", "i1")
	a.Description.ClientVersion = "10.11.0"
	a.Description.Snapshot = ingest.Title{Type: "Episode", SeriesName: "A series", Index: ref(0), ParentIndex: ref(2)}
	a.Play.Now = play.Gauges{Position: 90 * time.Second, DerivedSpeed: ref(1.5), TranscodeProgress: ref(42.0)}
	a.Play.Segment.Projection = play.Projection{
		PlayMethod: "Transcode", Container: "mkv", DeliveredContainer: "ts", ServerHWSetting: "vaapi",
		TranscodeReasons: []string{"VideoCodecNotSupported"}, Bitrate: ref(int64(4_000_000)), BitrateSource: play.FromTranscode,
		Video: &play.Selected{Decision: play.Transcoded, Delivered: play.Delivered{Codec: "h264", Width: ref(1280), Height: ref(720)},
			Source: &play.SourceStream{Codec: "hevc", Width: ref(3840), Height: ref(2160), VideoRangeType: "HDR10"}},
		Audio: &play.Selected{Decision: play.Copy, Delivered: play.Delivered{Codec: "eac3", Channels: ref(6)},
			Source: &play.SourceStream{Codec: "eac3", Language: "eng", ChannelLayout: "5.1", SpatialFormat: "DolbyAtmos"}},
		Subtitle: &play.Selected{Decision: play.BurnIn, Derived: true, Source: &play.SourceStream{Codec: "pgssub", Language: "fre"}},
	}
	a.Play.Live = &play.LiveChannel{Channel: "News", Number: "7", Program: &play.Program{Title: "Evening",
		Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)}}
	a.Last = ingest.Document{Source: "ws", SessionID: "s1", Body: json.RawMessage(`{"Client":"Jellyfin Web"}`),
		Received: time.Date(2026, 1, 1, 0, 0, 5, 0, time.UTC)}
	return a
}

// labels says how users are named and which are archived.
type labels map[string]string

// Label names the users given and says they are archived.
func (l labels) Label(_ context.Context, _ int64, user string) (string, bool, error) {
	return l[user], l[user] != "", nil
}

func newDetailWorld(t *testing.T) *liveWorld {
	t.Helper()
	l := &liveWorld{
		port:   &activityPort{open: []ingest.Activity{detailed()}},
		broker: live.New(64, 64), links: &linked{by: map[int64]map[int64]map[string]bool{}},
	}
	d := deps()
	d.Activity, d.Broker, d.Links = l.port, l.broker, l.links
	d.Users = labels{"a": "Ada"}
	l.world = newWorld(t, d)
	l.links.set(l.ids["user"], map[int64]map[string]bool{1: {"a": true}})
	return l
}

func TestActivity_CarriesEveryFieldOfTheStream(t *testing.T) {
	w := newDetailWorld(t)

	got := w.as("admin", http.MethodGet, "/api/v1/activity")

	conforms(t, spec(t), http.MethodGet, "/api/v1/activity", got)
	body := got.Body.String()
	for _, want := range []string{
		`"clientVersion":"10.11.0"`, `"userName":"Ada"`, `"userArchived":true`, `"address":"203.0.113.9"`,
		`"index":0`, `"parentIndex":2`, `"positionSeconds":90`, `"serverHardwareSetting":"vaapi"`,
		`"bitrateSource":"transcode"`, `"transcodeSpeed":1.5`, `"transcodeProgress":42`,
		`"video":{"decision":"transcode","source":{"codec":"hevc","videoRangeType":"HDR10","width":3840,"height":2160}`,
		`"delivered":{"codec":"h264","width":1280,"height":720}`, `"spatialFormat":"DolbyAtmos"`, `"channelLayout":"5.1"`,
		`"subtitle":{"decision":"burn_in","derived":true`, `"liveChannel":{"channel":"News","number":"7","program":{"title":"Evening"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
	}
}

// What Jellyfin did not report is absent, never zero.
func TestActivity_LeavesOutWhatWasNotReported(t *testing.T) {
	w := newLiveWorld(t, 0)

	body := w.as("admin", http.MethodGet, "/api/v1/activity").Body.String()

	for _, absent := range []string{"video", "audio", "subtitle", "bitsPerSecond", "transcodeSpeed", "transcodeProgress", "liveChannel", "runtimeSeconds", "userArchived"} {
		if strings.Contains(body, `"`+absent+`"`) {
			t.Errorf("%s in %s", absent, body)
		}
	}
}

func TestActivity_AUserIsNotShownAddresses(t *testing.T) {
	w := newDetailWorld(t)

	got := w.as("user", http.MethodGet, "/api/v1/activity")

	if !strings.Contains(got.Body.String(), "p-a") || strings.Contains(got.Body.String(), "203.0.113.9") {
		t.Errorf("%s", got.Body)
	}
}

func TestStreamInfo_IsTheStoredDocumentForAdministrators(t *testing.T) {
	w := newDetailWorld(t)
	path := "/api/v1/activity/p-a/stream-info"

	got := w.as("admin", http.MethodGet, path)

	conforms(t, spec(t), http.MethodGet, "/api/v1/activity/{id}/stream-info", got)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"session":{"Client":"Jellyfin Web"}`) {
		t.Errorf("%d %s", got.Code, got.Body)
	}
	for who, want := range map[string]int{"viewer": http.StatusForbidden, "user": http.StatusForbidden, "anonymous": http.StatusUnauthorized} {
		if got := w.as(who, http.MethodGet, path); got.Code != want {
			t.Errorf("%s: %d, want %d", who, got.Code, want)
		}
	}
	if got := w.as("admin", http.MethodGet, "/api/v1/activity/gone/stream-info"); got.Code != http.StatusNotFound {
		t.Errorf("a play that is not open: %d", got.Code)
	}
}
