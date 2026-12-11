// Package history is what is asked of the plays that have been recorded
// (docs/SCOPE.md 3.3).
package history

import (
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// ErrNotFound is a play that does not exist, or is not the caller's to see.
var ErrNotFound = errors.New("no such play")

// Sort is a column rows can be ordered by.
type Sort string

// The columns, a closed set (C18).
const (
	ByDate     Sort = "date"
	ByStarted  Sort = "started"
	ByStopped  Sort = "stopped"
	ByDuration Sort = "duration"
	ByPaused   Sort = "paused"
	ByUser     Sort = "user"
	ByAddress  Sort = "ip"
	ByPlatform Sort = "platform"
	ByProduct  Sort = "product"
	ByPlayer   Sort = "player"
	ByTitle    Sort = "title"
)

var sorts = []Sort{ByDate, ByStarted, ByStopped, ByDuration, ByPaused, ByUser, ByAddress, ByPlatform, ByProduct, ByPlayer, ByTitle}

// Valid reports whether the column is one of them.
func (s Sort) Valid() bool { return slices.Contains(sorts, s) }

// Counted says whether plays too short to count are listed (P3).
type Counted string

// The choices.
const (
	CountedOnly   Counted = "true"
	UncountedOnly Counted = "false"
	CountedAll    Counted = "all"
)

// Query selects plays. A zero field does not filter.
type Query struct {
	// Account limits the plays to the Jellyfin users linked to it; zero for no
	// limit. It is part of the query, ahead of any page (B31).
	Account int64
	// SearchAddresses lets Search match the viewer's address.
	SearchAddresses bool

	Server, UserID, Library         int64
	User, Item, Parent, Grandparent string
	// Within is an item, or a series, season, album or artist it is part of.
	Within string
	// Provider and ProviderID name an item as another catalogue does.
	Provider, ProviderID string
	From, Until          time.Time // started in [From, Until)
	Classes              []string
	Decision             string
	GroupID              string
	IDs                  []string
	Search               string

	Grouping, IncludeActivity, IncludeArchived bool
	Counted                                    Counted

	Sort          Sort
	Descending    bool
	Offset, Limit int
}

// Row is a play, or a group of plays read as one: times, durations and what was
// watched are of the group, the rest of its latest play.
type Row struct {
	ID, GroupID string
	PlayIDs     []string

	Server, UserID, Library          int64
	User, FriendlyName               string
	UserArchived                     bool
	ItemID, Title                    string
	Snapshot                         json.RawMessage
	Class                            string
	Client, ClientVersion            string
	DeviceName, DeviceType           string
	Address, Network                 string
	StartedAt                        time.Time
	StoppedAt                        *time.Time // nil while playing
	PlayMs, PausedMs, UnobservedMs   int64
	Percent                          *float64
	Watched, Counted, Open           bool
	Decision                         string
	LiveChannel, LiveProgram         string
	MediaSourceID, EndReason         string
	PauseCount                       int
	StartTicks, FinalTicks, RunTicks *int64
}

// Page is rows with the totals under them: of everything the caller may see,
// and of what the query selects.
type Page struct {
	Rows                         []Row
	Total, Filtered              int
	DurationMs, FilteredDuration int64
}

// Stream is one selected stream of a play from one time to another.
type Stream struct {
	Kind              string
	Segment           int
	From              time.Time
	To                *time.Time
	Source, Delivered json.RawMessage
	Decision          string
	TranscodeReasons  []string
	Hardware          string
}

// Change is a change of what was streamed.
type Change struct {
	At            time.Time
	PositionTicks *int64
	Changes       json.RawMessage
	Cause         string
}

// Detail is one play with all that was recorded of its streams.
type Detail struct {
	Row
	Streams      []Stream
	Changes      []Change
	Participants []string
}
