package ingest

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/live"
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
	// Broker is told of each change to a play; nil tells no one.
	Broker *live.Broker
	// Refresh is how often a play that only moved on is announced: the
	// activity refresh setting. Five seconds when nil.
	Refresh func(context.Context) time.Duration
	// Grouping is how resumed plays are joined: the history settings. The
	// default when nil.
	Grouping func(context.Context) play.Grouping
}

// view is what a worker shows of itself, for metrics and status.
type view struct {
	status Status
	header play.Header
	open   []Activity
}

// Service runs one worker for each server this process holds the lease of.
type Service struct {
	cfg Config

	mu      sync.Mutex
	views   map[int64]*view
	workers map[int64]*worker
}

// New returns a service.
func New(cfg Config) *Service {
	if cfg.Supervise <= 0 {
		cfg.Supervise = 10 * time.Second
	}
	if cfg.NewID == nil {
		cfg.NewID = newID
	}
	return &Service{cfg: cfg, views: map[int64]*view{}, workers: map[int64]*worker{}}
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
	w := newWorker(s.cfg, server, lease, s.show)
	mu.Lock()
	workers[server.ID] = running{stop}
	mu.Unlock()
	s.mu.Lock()
	s.workers[server.ID] = w
	s.mu.Unlock()
	wg.Go(func() {
		defer func() {
			stop()
			close(w.finished)
			s.mu.Lock()
			delete(s.workers, server.ID)
			s.mu.Unlock()
			s.show(server.ID, nil)
			lease.Release()
			mu.Lock()
			delete(workers, server.ID)
			mu.Unlock()
		}()
		if err := w.run(work); err != nil && work.Err() == nil && ctx.Err() == nil {
			s.cfg.Logger.Error("ingest of a server stopped", "server", server.ID, "error", err)
		}
	})
}

// Activity is an open play as live activity shows it.
type Activity struct {
	Server      int64
	Play        play.Instance
	Description Description
	// Last is the session document last seen of the play, as it is stored.
	Last Document
	// StopRequested is when a stop was last asked of the play's client; zero
	// when none was.
	StopRequested time.Time
}

// Why a command was not carried out.
var (
	ErrNoPlay  = errors.New("there is no such open play")
	ErrNotHeld = errors.New("this process does not read that server")
)

// Activity lists the open plays of the servers this process reads, oldest first.
func (s *Service) Activity() []Activity {
	s.mu.Lock()
	var all []Activity
	for _, v := range s.views {
		all = append(all, v.open...)
	}
	s.mu.Unlock()
	slices.SortFunc(all, func(a, b Activity) int {
		return cmp.Or(a.Play.StartedAt.Compare(b.Play.StartedAt), strings.Compare(a.Play.ID, b.Play.ID))
	})
	return all
}

// Stop asks the client of an open play to stop, after showing it message when
// there is one. Whether it did is seen in the next snapshots: the play closes
// or an event says it did not.
func (s *Service) Stop(ctx context.Context, playID, message string) error {
	s.mu.Lock()
	var holder *worker
	for id, v := range s.views {
		if slices.ContainsFunc(v.open, func(a Activity) bool { return a.Play.ID == playID }) {
			holder = s.workers[id]
		}
	}
	s.mu.Unlock()
	if holder == nil {
		return ErrNoPlay
	}
	return holder.command(ctx, func(ctx context.Context) (error, error) { return holder.stop(ctx, playID, message), nil })
}

// CloseOpen closes the open plays of a server as an administrator's action and
// reports how many. A client that is still playing opens a play again when it
// next checks in.
func (s *Service) CloseOpen(ctx context.Context, serverID int64) (int, error) {
	s.mu.Lock()
	holder := s.workers[serverID]
	s.mu.Unlock()
	if holder == nil {
		return 0, ErrNotHeld
	}
	var closed int
	err := holder.command(ctx, func(ctx context.Context) (error, error) {
		events, err := holder.inputEvents(ctx, play.AdminClose{}, nil)
		closed = len(events)
		return nil, err
	})
	return closed, err
}
