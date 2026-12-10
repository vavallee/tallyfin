package catalogue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/servers"
)

// The names of the two jobs.
const (
	Kind       = "catalogue"
	KindRecent = "catalogue.recent"
)

const (
	pageSize = 200
	// A page starts this far after the last, so that up to ten items deleted
	// while a library is read move none past both pages.
	pageStep = 190
	// recentCount is how many of the newest items of a library are looked at.
	recentCount = 50
	fullEvery   = 7 * 24 * time.Hour
	// overlap allows for the clocks of the two hosts differing.
	overlap      = 15 * time.Minute
	defaultPause = 500 * time.Millisecond
)

// pace for a run over every server.
var pace = jobs.Pace{Concurrency: 2, Interval: time.Second, Budget: 55 * time.Minute}

// ErrNotFound is a library that does not exist.
var ErrNotFound = errors.New("no such library")

// Payload is a job's: a zero Server means every server. A Library is read in
// full, whatever is due.
type Payload struct {
	Server  int64 `json:"server,omitempty"`
	Library int64 `json:"library,omitempty"`
}

// Library is one of a server's libraries and when it was last read.
type Library struct {
	ID         int64
	ItemID     string
	Synced     time.Time // zero: never
	FullSynced time.Time
}

// Page is items of a library as one answer held them.
type Page struct {
	Server, Library int64
	Items           []jellyfin.Item
	Seen            time.Time
	// Rewrite writes the files of an item even when they have not changed.
	Rewrite bool
}

// Store keeps the catalogue.
type Store interface {
	// Libraries are those the server still lists.
	Libraries(ctx context.Context, serverID int64) ([]Library, error)
	// ServerOf is the server of a library, or ErrNotFound.
	ServerOf(ctx context.Context, libraryID int64) (int64, error)
	Save(ctx context.Context, page Page) error
	// Completed records a pass that read all of a library. After a full one,
	// what it did not see is marked removed.
	Completed(ctx context.Context, libraryID int64, started time.Time, full bool) error
	// Link joins items to their parents and plays to their items, and marks
	// removed the items of libraries no longer listed.
	Link(ctx context.Context, serverID int64) error
	// Relink moves the history of removed items to the one item that matches.
	Relink(ctx context.Context, serverID int64) error
	Ambiguous(ctx context.Context) ([]Ambiguity, error)
}

// Servers is what is asked of servers.Service.
type Servers interface {
	List(ctx context.Context) ([]servers.Server, error)
	Get(ctx context.Context, id int64) (servers.Server, error)
}

// Gateway reaches a server.
type Gateway = jellyfin.API

// Queue queues a job; false when one with the key already waits or runs.
type Queue func(ctx context.Context, kind, dedupeKey string, payload []byte) (bool, error)

// Service syncs the catalogue.
type Service struct {
	store   Store
	servers Servers
	gateway Gateway
	queue   Queue
	// Pause is between two pages of one server.
	Pause time.Duration
}

// New returns a Service.
func New(store Store, servers Servers, gateway Gateway, queue Queue) *Service {
	return &Service{store: store, servers: servers, gateway: gateway, queue: queue, Pause: defaultPause}
}

// Request queues a sync of what is due on one server.
func (s *Service) Request(ctx context.Context, serverID int64) (bool, error) {
	return s.enqueue(ctx, "server:"+strconv.FormatInt(serverID, 10), Payload{Server: serverID})
}

// Resync queues a full read of one library.
func (s *Service) Resync(ctx context.Context, libraryID int64) (bool, error) {
	serverID, err := s.store.ServerOf(ctx, libraryID)
	if err != nil {
		return false, err
	}
	return s.enqueue(ctx, "library:"+strconv.FormatInt(libraryID, 10), Payload{serverID, libraryID})
}

func (s *Service) enqueue(ctx context.Context, dedupeKey string, p Payload) (bool, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return false, err
	}
	return s.queue(ctx, Kind, dedupeKey, payload)
}

// Run is the job that reads what is due: what changed since the last pass, and
// weekly everything.
func (s *Service) Run(ctx context.Context, payload []byte) error {
	// Re-linking waits until a server's libraries have all been read: a second
	// candidate may be in one not yet read.
	return s.each(ctx, payload, s.pass, s.store.Relink)
}

// RunRecent is the job that looks for what was lately added.
func (s *Service) RunRecent(ctx context.Context, payload []byte) error {
	return s.each(ctx, payload, s.recent, func(context.Context, int64) error { return nil })
}

type read func(ctx context.Context, client *jellyfin.Client, serverID int64, library Library, forced bool) error

// finish follows a server whose libraries were all read.
type finish func(ctx context.Context, serverID int64) error

// each reads the libraries the payload names. A server's first failure ends its
// turn: the rest of its libraries would fail alike.
func (s *Service) each(ctx context.Context, payload []byte, how read, after finish) error {
	var p Payload
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
	}
	one := func(ctx context.Context, server servers.Server) error {
		if err := s.server(ctx, server, p.Library, how, after); err != nil {
			return fmt.Errorf("server %d: %w", server.ID, err)
		}
		return nil
	}
	if p.Server == 0 {
		all, err := s.servers.List(ctx)
		if err != nil {
			return err
		}
		return jobs.FanOut(ctx, pace, all, one)
	}
	server, err := s.servers.Get(ctx, p.Server)
	if errors.Is(err, servers.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return one(ctx, server)
}

func (s *Service) server(ctx context.Context, server servers.Server, only int64, how read, after finish) error {
	libraries, err := s.store.Libraries(ctx, server.ID)
	if err != nil {
		return err
	}
	client := jellyfin.New(s.gateway, server.UpstreamID)
	for _, library := range libraries {
		if only != 0 && library.ID != only {
			continue
		}
		if err = how(ctx, client, server.ID, library, only != 0); err != nil {
			break
		}
	}
	if linkErr := s.store.Link(ctx, server.ID); err != nil || linkErr != nil {
		return errors.Join(err, linkErr)
	}
	return after(ctx, server.ID)
}

func (s *Service) pass(ctx context.Context, client *jellyfin.Client, serverID int64, library Library, forced bool) error {
	started := time.Now()
	full := forced || library.FullSynced.IsZero() || started.Sub(library.FullSynced) >= fullEvery
	query := jellyfin.ItemsQuery{Parent: library.ItemID, OldestCreated: true, Limit: pageSize}
	if !full {
		query.SavedSince = library.Synced.Add(-overlap)
	}
	for ; ; query.Start += pageStep {
		items, err := client.Items(ctx, query)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return s.store.Completed(ctx, library.ID, started, full)
		}
		if err := s.save(ctx, Page{serverID, library.ID, items, started, forced}); err != nil {
			return err
		}
		if err := s.rest(ctx); err != nil {
			return err
		}
	}
}

func (s *Service) recent(ctx context.Context, client *jellyfin.Client, serverID int64, library Library, _ bool) error {
	items, err := client.Items(ctx, jellyfin.ItemsQuery{Parent: library.ItemID, NewestCreated: true, Limit: recentCount})
	if err != nil {
		return err
	}
	return s.save(ctx, Page{Server: serverID, Library: library.ID, Items: items, Seen: time.Now()})
}

// save leaves out local extras, which are not recorded (SCOPE.md L2).
func (s *Service) save(ctx context.Context, page Page) error {
	page.Items = slices.DeleteFunc(page.Items, func(i jellyfin.Item) bool { return i.ExtraType != "" })
	return s.store.Save(ctx, page)
}

func (s *Service) rest(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.Pause):
		return nil
	}
}
