package catalogue

import "context"

// Jellyfin's item id is a hash of the type and path, so a renamed or moved file
// is a new item (SCOPE.md 3.6). History of the old one is moved when exactly
// one item matches it; with more, an administrator is shown them.

// Match is an item as a re-link sees it.
type Match struct {
	ID     int64
	ItemID string
	Name   string
	Path   string // administrators only
}

// Ambiguity is a removed item with history and the items that could be it.
type Ambiguity struct {
	Server     int64
	Item       Match
	Kind       string
	Plays      int
	Candidates []Match
}

// Ambiguous lists what was not re-linked because more than one item matches.
func (s *Service) Ambiguous(ctx context.Context) ([]Ambiguity, error) {
	return s.store.Ambiguous(ctx)
}
