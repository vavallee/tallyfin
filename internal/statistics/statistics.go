// Package statistics is what is counted from the recorded plays
// (docs/SCOPE.md 3.4 and 3.5). Which plays, a history.Query says.
package statistics

import "time"

// Dimension is what plays are ranked or split by.
type Dimension string

// The dimensions.
const (
	Movie     Dimension = "movie"
	Show      Dimension = "show"
	Artist    Dimension = "artist"
	Library   Dimension = "library"
	User      Dimension = "user"
	Client    Dimension = "client"
	Player    Dimension = "player" // a device
	MediaType Dimension = "media_type"
	Decision  Dimension = "decision"
)

// Order is what rows are ranked by.
type Order string

// The orders.
const (
	ByPlays    Order = "plays"
	ByDuration Order = "duration"
	ByUsers    Order = "users" // how many people, for what is popular
)

// Totals is how much was played.
type Totals struct {
	Plays      int
	DurationMs int64
}

// Rank is one thing and how much it was played. Server is set where the id is
// a Jellyfin item's.
type Rank struct {
	Server   int64
	ID, Name string
	Totals
	Users      int
	LastPlayed time.Time
	// Split is the plays by decision, when asked for.
	Split map[string]int
}

// Watched is a play that was watched to the end.
type Watched struct {
	Server             int64
	ItemID, Name, User string
	Series             string
	At                 time.Time
}

// Point is what one bucket holds of one line.
type Point struct {
	Label, Name string
	Totals
}

// Size is how much was played at one picture size.
type Size struct {
	Width, Height int
	Decision      string
	Totals
}

// Shelf is a library and what it holds, by item kind.
type Shelf struct {
	ID, Server int64
	Name       string
	Counts     map[string]int
}

// Added is an item new to a library.
type Added struct {
	Server             int64
	ItemID, Name, Kind string
	Library, Series    string
	At                 time.Time
}

// Preferences are how an account reads dates; empty where it has not said.
type Preferences struct {
	TimeZone  string `json:"timeZone"`
	WeekStart string `json:"weekStart"`
}
