package serversync

import (
	"context"
	"slices"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
)

const (
	// An item's library is asked for again after this long: items move.
	libraryTTL = 12 * time.Hour
	// maxResolved bounds what is remembered.
	maxResolved = 10000
)

type itemKey struct {
	server int64
	item   string
}

type resolved struct {
	library string // empty: the item is in none
	at      time.Time
}

// Excluded reports whether a play of the item by the user must not be stored,
// either because of the user or of the item's library. An error means it is
// not known, and the caller must not store the play.
//
// Jellyfin is asked only when the server has an excluded library.
func (s *Service) Excluded(ctx context.Context, serverID int64, userID, itemID string) (bool, error) {
	if excluded, err := s.store.UserExcluded(ctx, serverID, userID); err != nil || excluded {
		return excluded, err
	}
	libraries, err := s.store.ExcludedLibraries(ctx, serverID)
	if err != nil || len(libraries) == 0 {
		return false, err
	}
	library, err := s.libraryOf(ctx, serverID, userID, itemID)
	if err != nil {
		return false, err
	}
	return slices.Contains(libraries, library), nil
}

// libraryOf is the library of an item, from its ancestors asked for a user
// (ROADMAP.md V10). An extra has none.
func (s *Service) libraryOf(ctx context.Context, serverID int64, userID, itemID string) (string, error) {
	key := itemKey{serverID, itemID}
	s.mu.Lock()
	known, found := s.library[key]
	s.mu.Unlock()
	if found && time.Since(known.at) < libraryTTL {
		return known.library, nil
	}
	server, err := s.servers.Get(ctx, serverID)
	if err != nil {
		return "", err
	}
	above, err := jellyfin.New(s.gateway, server.UpstreamID).Ancestors(ctx, itemID, userID)
	if err != nil {
		return "", err
	}
	library := ""
	if i := slices.IndexFunc(above, func(one jellyfin.Item) bool { return one.Type == "CollectionFolder" }); i >= 0 {
		library = above[i].ID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.library) >= maxResolved {
		clear(s.library)
	}
	s.library[key] = resolved{library, time.Now()}
	return library, nil
}
