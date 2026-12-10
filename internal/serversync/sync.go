// Package serversync keeps the users and libraries of each server
// (docs/ARCHITECTURE.md 4.1, 4.2) and says what must not be recorded
// (docs/THREAT_MODEL.md 8).
//
// A failed or missing answer changes nothing (C20). What a successful answer
// no longer lists is marked deleted, never removed, and users are matched by
// id, never by name (SCOPE.md L17).
package serversync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/servers"
)

// Kind is the name of the sync job.
const Kind = "sync"

// What can be read again.
const (
	Users     = "users"
	Libraries = "libraries"
)

// pace for a run over every server.
var pace = jobs.Pace{Concurrency: 2, Interval: time.Second, Budget: 8 * time.Minute}

// Payload is a job's: a zero Server means every server, an empty Kind both.
type Payload struct {
	Server int64  `json:"server,omitempty"`
	Kind   string `json:"kind,omitempty"`
}

// Store keeps users and libraries.
type Store interface {
	// SaveUsers writes what the server listed and marks the rest deleted,
	// keeping what an administrator set on each.
	SaveUsers(ctx context.Context, serverID int64, users []jellyfin.User) error
	SaveLibraries(ctx context.Context, serverID int64, libraries []jellyfin.Library) error
	// UserExcluded is false for a user not yet known.
	UserExcluded(ctx context.Context, serverID int64, jellyfinUserID string) (bool, error)
	// ExcludedLibraries are the Jellyfin ids of the libraries not recorded.
	ExcludedLibraries(ctx context.Context, serverID int64) ([]string, error)
}

// Servers is what is asked of servers.Service.
type Servers interface {
	List(ctx context.Context) ([]servers.Server, error)
	Get(ctx context.Context, id int64) (servers.Server, error)
}

// Gateway reaches a server.
type Gateway = jellyfin.API

// Queue queues a sync job; false when one with the key already waits or runs.
type Queue func(ctx context.Context, dedupeKey string, payload []byte) (bool, error)

// Service syncs.
type Service struct {
	store   Store
	servers Servers
	gateway Gateway
	queue   Queue
	// LibrariesRead is told each time a server's libraries have been stored.
	LibrariesRead func(ctx context.Context, serverID int64)

	mu      sync.Mutex
	library map[itemKey]resolved
}

// New returns a Service.
func New(store Store, servers Servers, gateway Gateway, queue Queue) *Service {
	return &Service{
		store: store, servers: servers, gateway: gateway, queue: queue, library: map[itemKey]resolved{},
		LibrariesRead: func(context.Context, int64) {},
	}
}

// Request queues a sync of one server.
func (s *Service) Request(ctx context.Context, serverID int64, kind string) (bool, error) {
	if kind != "" && kind != Users && kind != Libraries {
		return false, fmt.Errorf("unknown sync kind %q", kind)
	}
	if _, err := s.servers.Get(ctx, serverID); err != nil {
		return false, err
	}
	payload, err := json.Marshal(Payload{serverID, kind})
	if err != nil {
		return false, err
	}
	return s.queue(ctx, "server:"+strconv.FormatInt(serverID, 10)+":"+kind, payload)
}

// Run is the job.
func (s *Service) Run(ctx context.Context, payload []byte) error {
	var p Payload
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
	}
	if p.Server == 0 {
		all, err := s.servers.List(ctx)
		if err != nil {
			return err
		}
		return jobs.FanOut(ctx, pace, all, func(ctx context.Context, server servers.Server) error {
			return s.one(ctx, server, p.Kind)
		})
	}
	server, err := s.servers.Get(ctx, p.Server)
	if errors.Is(err, servers.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.one(ctx, server, p.Kind)
}

func (s *Service) one(ctx context.Context, server servers.Server, kind string) error {
	client := jellyfin.New(s.gateway, server.UpstreamID)
	var errUsers, errLibraries error
	if kind != Libraries {
		errUsers = s.users(ctx, client, server.ID)
	}
	if kind != Users {
		errLibraries = s.libraries(ctx, client, server.ID)
	}
	if err := errors.Join(errUsers, errLibraries); err != nil {
		return fmt.Errorf("server %d: %w", server.ID, err)
	}
	return nil
}

func (s *Service) users(ctx context.Context, client *jellyfin.Client, serverID int64) error {
	found, err := client.Users(ctx)
	if err != nil {
		return err
	}
	// A server with an API key has the account that made it.
	if len(found) == 0 {
		return errors.New("Jellyfin listed no users") //nolint:staticcheck // ST1005: a name
	}
	return s.store.SaveUsers(ctx, serverID, found)
}

func (s *Service) libraries(ctx context.Context, client *jellyfin.Client, serverID int64) error {
	found, err := client.Libraries(ctx)
	if err != nil {
		return err
	}
	if err := s.store.SaveLibraries(ctx, serverID, found); err != nil {
		return err
	}
	s.LibrariesRead(ctx, serverID)
	return nil
}
