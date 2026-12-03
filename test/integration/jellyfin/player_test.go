//go:build integration

package jellyfinit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/outbound"
)

// player is a simulated client application signed in as a user. Its reports
// make Jellyfin produce real sessions, check-ins and websocket messages.
type player struct {
	s          *server
	user, auth string
	device     string
	item       item
	playing    map[string]any
}

const playerName = "Synthetic Player"

// play signs a user in on their own device and starts an item.
func (s *server) play(t *testing.T, user string, what item, method string) *player {
	t.Helper()
	device := "it-player-" + user
	_, auth, err := s.signIn(t.Context(), user, playerName, device)
	if err != nil {
		t.Fatal(err)
	}
	p := &player{s: s, user: user, auth: auth, device: device, item: what}
	p.playing = map[string]any{
		"ItemId": what.ID, "MediaSourceId": what.ID, "PlayMethod": method, "PlaySessionId": "it-" + user,
		"CanSeek": true, "IsPaused": false, "PositionTicks": 0, "AudioStreamIndex": 1,
	}
	p.report(t, "/Sessions/Playing", 0)
	t.Cleanup(func() {
		// The test's context has ended by now.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.call(ctx, http.MethodPost, "/Sessions/Playing/Stopped", auth, p.playing, nil); err != nil {
			t.Errorf("stop: %v", err)
		}
	})
	return p
}

func (p *player) report(t *testing.T, path string, position time.Duration) {
	t.Helper()
	p.playing["PositionTicks"] = position.Nanoseconds() / 100
	if err := p.s.call(t.Context(), http.MethodPost, path, p.auth, p.playing, nil); err != nil {
		t.Fatal(err)
	}
}

func (p *player) progress(t *testing.T, position time.Duration) {
	t.Helper()
	p.report(t, "/Sessions/Playing/Progress", position)
}

// transcode asks for the stream, which starts ffmpeg, and reads it until the
// test ends.
func (p *player) transcode(t *testing.T) {
	t.Helper()
	address := fmt.Sprintf("%s/Videos/%s/stream.ts?videoCodec=h264&audioCodec=aac&videoBitRate=2000000"+
		"&static=false&mediaSourceId=%s&deviceId=%s&playSessionId=it-%s", p.s.base, p.item.ID, p.item.ID, p.device, p.user)
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", p.auth)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// The whole stream may be longer than the client's cap, which only ends
		// the download early.
		resp, err := p.s.http.Do(req)
		switch {
		case ctx.Err() != nil || errors.Is(err, outbound.ErrBodyTooLarge):
		case err != nil:
			t.Logf("stream: %v", err)
		case resp.Status != http.StatusOK:
			t.Logf("stream: status %d", resp.Status)
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}
