package ingest

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/servers"
)

// Config is what the service needs.
type Config struct {
	Servers  Servers
	Store    Store
	Excluder Excluder
	// Connect makes the connection to a server.
	Connect func(servers.Server) Connection
	// InstallID is this install's device id, whose session is not a viewer.
	InstallID string
	// KeepAddresses stores the addresses of viewers.
	KeepAddresses bool
	Logger        *slog.Logger
	// Reconcile is how often sessions are polled; never under 30 s. A minute
	// when zero.
	Reconcile time.Duration
	// Supervise is how often the list of servers is read; ten seconds when
	// zero.
	Supervise time.Duration
	// NewID names a play; a random UUID when nil.
	NewID func() string
}

// view is what a worker shows of itself, for metrics and status.
type view struct {
	status Status
	header play.Header
}

// Service runs one worker for each server this process holds the lease of.
type Service struct {
	cfg Config

	mu    sync.Mutex
	views map[int64]*view
}

// New returns a service.
func New(cfg Config) *Service {
	if cfg.Supervise <= 0 {
		cfg.Supervise = 10 * time.Second
	}
	if cfg.NewID == nil {
		cfg.NewID = newID
	}
	return &Service{cfg: cfg, views: map[int64]*view{}}
}

// newID is a random version 4 UUID.
func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (s *Service) show(id int64, v *view) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v == nil {
		delete(s.views, id)
		return
	}
	s.views[id] = v
}

// Statuses are the connections this process holds, by server id.
func (s *Service) Statuses() map[int64]Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[int64]Status, len(s.views))
	for id, v := range s.views {
		out[id] = v.status
	}
	return out
}

// running is a worker's goroutine.
type running struct{ stop context.CancelFunc }

// Run works until ctx ends: it starts a worker for each server it can lease,
// and ends those of servers that are gone. Open plays stay open.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	workers := map[int64]running{}
	defer func() {
		mu.Lock()
		for _, w := range workers {
			w.stop()
		}
		mu.Unlock()
		wg.Wait()
	}()
	ticker := time.NewTicker(s.cfg.Supervise)
	defer ticker.Stop()
	for {
		s.sweep(ctx, &wg, &mu, workers)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// sweep starts the workers that are missing and ends those that are not wanted.
func (s *Service) sweep(ctx context.Context, wg *sync.WaitGroup, mu *sync.Mutex, workers map[int64]running) {
	all, err := s.cfg.Servers.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.cfg.Logger.Warn("the servers could not be listed", "error", err)
		}
		return
	}
	wanted := map[int64]bool{}
	for _, server := range all {
		wanted[server.ID] = true
		mu.Lock()
		_, going := workers[server.ID]
		mu.Unlock()
		if !going {
			s.start(ctx, wg, mu, workers, server)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for id, w := range workers {
		if !wanted[id] {
			w.stop()
		}
	}
}

func (s *Service) start(ctx context.Context, wg *sync.WaitGroup, mu *sync.Mutex, workers map[int64]running, server servers.Server) {
	lease, ok, err := s.cfg.Store.Lease(ctx, server.ID)
	if err != nil {
		if ctx.Err() == nil {
			s.cfg.Logger.Warn("a server could not be leased", "server", server.ID, "error", err)
		}
		return
	}
	if !ok {
		return
	}
	work, stop := context.WithCancel(ctx)
	mu.Lock()
	workers[server.ID] = running{stop}
	mu.Unlock()
	wg.Go(func() {
		defer func() {
			stop()
			s.show(server.ID, nil)
			lease.Release()
			mu.Lock()
			delete(workers, server.ID)
			mu.Unlock()
		}()
		w := newWorker(s.cfg, server, lease, s.show)
		if err := w.run(work); err != nil && work.Err() == nil && ctx.Err() == nil {
			s.cfg.Logger.Error("ingest of a server stopped", "server", server.ID, "error", err)
		}
	})
}
