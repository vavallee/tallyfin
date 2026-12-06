//go:build integration

package jellyfinit

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/servers"
)

// plays is the store of ingest, in memory: one lease that holds what was
// saved. The database store is tested against PostgreSQL in internal/ingest.
type plays struct {
	mu     sync.Mutex
	events []play.Event
}

func (p *plays) Lease(context.Context, int64) (ingest.Lease, bool, error) { return p, true, nil }
func (p *plays) Load(context.Context) (ingest.Saved, error)               { return ingest.Saved{}, nil }
func (p *plays) Connected(context.Context, ingest.Change) error           { return nil }
func (p *plays) Release()                                                 {}

func (p *plays) Save(_ context.Context, b ingest.Batch) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, b.Events...)
	return nil
}

func (p *plays) of(kind play.EventKind) []play.Instance {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []play.Instance
	for _, e := range p.events {
		if e.Kind == kind {
			out = append(out, e.Play)
		}
	}
	return out
}

type onlyServer struct{}

func (onlyServer) List(context.Context) ([]servers.Server, error) {
	return []servers.Server{{ID: 1, UpstreamID: 1}}, nil
}

func (onlyServer) Get(context.Context, int64) (servers.Server, error) {
	return servers.Server{ID: 1, UpstreamID: 1}, nil
}

type nobody struct{}

func (nobody) Excluded(context.Context, int64, string, string) (bool, error) { return false, nil }

// sessionsInterval is how late the websocket may be with a change.
const receiveLatency = 6 * time.Second

// M1.8: a play on this image is one closed, counted play whose time is the
// time it was played, give or take the time to receive it.
func TestIntegration_SimulatedPlayBecomesOneClosedCountedPlay(t *testing.T) {
	store := &plays{}
	service := ingest.New(ingest.Config{
		Servers: onlyServer{}, Store: store, Excluder: nobody{}, InstallID: "it-tallyfin", KeepAddresses: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Supervise: 100 * time.Millisecond,
		Connect: func(servers.Server) ingest.Connection {
			return ingest.Jellyfin(jellyfin.New(shared.manager(t, shared.apiKey), 1))
		},
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	if err := poll(within(t, 30*time.Second), "a subscription", func() (bool, error) {
		return service.Statuses()[1] == ingest.Subscribed, nil
	}); err != nil {
		t.Fatal(err)
	}

	const played = 25 * time.Second
	p := shared.play(t, "alice", shared.item(t, track), "DirectPlay")
	began := time.Now()
	for time.Since(began) < played {
		time.Sleep(5 * time.Second)
		p.progress(t, time.Since(began))
	}
	p.report(t, "/Sessions/Playing/Stopped", time.Since(began))
	elapsed := time.Since(began)
	if err := poll(within(t, time.Minute), "the play to close", func() (bool, error) {
		return len(store.of(play.Closed)) > 0, nil
	}); err != nil {
		t.Fatal(err)
	}

	opened, closed := store.of(play.Opened), store.of(play.Closed)
	if len(opened) != 1 || len(closed) != 1 {
		t.Fatalf("%d opened, %d closed", len(opened), len(closed))
	}
	got := closed[0]
	if got.EndReason != play.Stopped || !got.Counted || got.Class != play.Track ||
		got.PlayedFor < elapsed-receiveLatency || got.PlayedFor > elapsed+receiveLatency {
		t.Errorf("played for %s of %s: %+v", got.PlayedFor, elapsed, got)
	}
}
