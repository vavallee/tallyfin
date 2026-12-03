//go:build integration

package jellyfinit

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
)

var identifier = regexp.MustCompile(`[0-9a-f]{32}`)

// recording passes the client's requests on and keeps the answers, redacted.
type recording struct {
	jellyfin.API
	t        *testing.T
	recorder *fixture.Recorder
}

func (r recording) Do(ctx context.Context, id int64, req outbound.Request) (*outbound.Response, error) {
	response, err := r.API.Do(ctx, id, req)
	if err == nil && !strings.Contains(req.Path, "/Images/") {
		route := "GET " + identifier.ReplaceAllString(req.Path, "{id}")
		if recordErr := r.recorder.Response(route, response.Status, response.Body); recordErr != nil {
			r.t.Errorf("%s: %v", route, recordErr)
		}
	}
	return response, err
}

// TestIntegration_Record writes what this server says into
// $TALLYFIN_IT_RECORD/<version>/, to be committed under
// internal/jellyfin/testdata/jellyfin.
func TestIntegration_Record(t *testing.T) {
	root := os.Getenv("TALLYFIN_IT_RECORD")
	if root == "" {
		t.Skip("TALLYFIN_IT_RECORD names no directory")
	}
	ctx := within(t, time.Minute)
	public, err := client(t).PublicInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, public.Version)
	recorder := fixture.NewRecorder(dir)
	manager := shared.manager(t, shared.apiKey)
	c := jellyfin.New(recording{manager, t, recorder}, 1)

	direct := shared.play(t, "bob", shared.item(t, smallMovie), "DirectPlay")
	transcoded := shared.play(t, "carol", shared.item(t, largeMovie), "Transcode")
	transcoded.transcode(t)
	awaitSession(t, client(t), "carol", func(s jellyfin.Session) bool {
		transcoded.progress(t, 10*time.Second)
		return s.TranscodingInfo != nil && s.PlayState.PlayMethod == "Transcode"
	})

	recordMessages(ctx, t, manager, recorder, direct)
	recordAnswers(ctx, t, c)

	dropped, err := recorder.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("recorded %s; fields dropped: %s", dir, strings.Join(dropped, " "))
}

func recordAnswers(ctx context.Context, t *testing.T, c *jellyfin.Client) {
	t.Helper()
	_, errPublic := c.PublicInfo(ctx)
	_, errInfo := c.Info(ctx)
	_, errThresholds := c.Configuration(ctx)
	_, errNetwork := c.Network(ctx)
	_, errSessions := c.Sessions(ctx)
	_, errUsers := c.Users(ctx)
	_, errLibraries := c.Libraries(ctx)
	items, errItems := c.Items(ctx, jellyfin.ItemsQuery{Limit: 200})
	for _, err := range []error{errPublic, errInfo, errThresholds, errNetwork, errSessions, errUsers, errLibraries, errItems} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Ancestors(ctx, items[0].ID); err != nil {
		t.Fatal(err)
	}
}

// recordMessages keeps the websocket's messages until one shows a play, or, on
// a server that sends an API key none, whatever came in a few seconds.
func recordMessages(ctx context.Context, t *testing.T, manager *outbound.Manager, recorder *fixture.Recorder, p *player) {
	t.Helper()
	socket, err := manager.Dial(ctx, 1, outbound.Request{Path: "/socket"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = socket.Close() }()
	for _, message := range []string{`{"MessageType":"SessionsStart","Data":"0,1000"}`, `{"MessageType":"KeepAlive"}`} {
		if err := socket.Write(ctx, []byte(message)); err != nil {
			t.Fatal(err)
		}
	}
	p.progress(t, time.Minute)
	reading, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	shown := 0
	for shown < 1 {
		data, err := socket.Read(reading)
		if err != nil {
			break
		}
		if err := recorder.Message(data); err != nil {
			t.Fatal(err)
		}
		var message struct{ MessageType string }
		if json.Unmarshal(data, &message) == nil && message.MessageType == jellyfin.MessageSessions {
			shown++
		}
	}
	if shown == 0 && pushesToAPIKeys() {
		t.Error("no Sessions message to record")
	}
}
