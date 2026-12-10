package ingest

import (
	"context"
	"encoding/json"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/servers"
)

// Connection is what ingest asks of one Jellyfin server. It makes no other
// call (C19).
type Connection interface {
	// Ping reads the public information past holds and the breaker, which only
	// tells a server that is upgrading from one that refuses (ROADMAP.md V12).
	Ping(ctx context.Context) error
	Sessions(ctx context.Context) ([]jellyfin.Session, error)
	Subscribe(ctx context.Context, interval time.Duration) (Stream, error)
	// Stop asks the client of a session to stop; it may ignore the request.
	Stop(ctx context.Context, session string) error
	// Message shows text on the screen of a session.
	Message(ctx context.Context, session, header, text string, shown time.Duration) error
}

// Stream is an open websocket.
type Stream interface {
	Next(ctx context.Context) (jellyfin.Event, error)
	Close() error
}

// Servers lists the configured servers.
type Servers interface {
	List(ctx context.Context) ([]servers.Server, error)
	Get(ctx context.Context, id int64) (servers.Server, error)
}

// Excluder says whether a user's play of an item must not be stored. An error
// means it is not known.
type Excluder interface {
	Excluded(ctx context.Context, serverID int64, userID, itemID string) (bool, error)
}

// Store keeps what ingest produces.
type Store interface {
	// Lease reports false while another process works on the server.
	Lease(ctx context.Context, serverID int64) (Lease, bool, error)
}

// Lease is the right to write one server's plays. A write after the right was
// lost fails.
type Lease interface {
	Load(ctx context.Context) (Saved, error)
	// Save writes a batch in one transaction.
	Save(ctx context.Context, batch Batch) error
	// Connected adds to the server's connection history.
	Connected(ctx context.Context, change Change) error
	Release()
}

// Saved is what a worker resumes from.
type Saved struct {
	State play.State `json:"state"`
	// Last is the last document seen of each open play, by play id.
	Last map[string]Document `json:"last,omitempty"`
	// Described is what was stored once about each open play, by play id.
	Described map[string]Description `json:"described,omitempty"`
}

// Document is a session as Jellyfin sent it, cleaned for storage
// (docs/ARCHITECTURE.md 4.3).
type Document struct {
	// Source is "ws" or "poll".
	Source    string          `json:"source"`
	SessionID string          `json:"session"`
	Body      json.RawMessage `json:"body"`
	Received  time.Time       `json:"received"`
}

// Payload is a document to store with a play.
type Payload struct {
	PlayID string
	Document
}

// Description is what is stored once, when a play opens.
type Description struct {
	UserName, Title                               string
	Snapshot                                      Title
	Client, ClientVersion, DeviceName, DeviceType string
}

// Title is how an item was named when it was played, readable after the item
// is gone. A nil number was not reported; zero is a number.
type Title struct {
	Type           string   `json:"type,omitempty"`
	SeriesName     string   `json:"seriesName,omitempty"`
	SeasonName     string   `json:"seasonName,omitempty"`
	Index          *int     `json:"index,omitempty"`
	ParentIndex    *int     `json:"parentIndex,omitempty"`
	ProductionYear int      `json:"productionYear,omitempty"`
	Album          string   `json:"album,omitempty"`
	AlbumArtist    string   `json:"albumArtist,omitempty"`
	Artists        []string `json:"artists,omitempty"`
	ChannelName    string   `json:"channelName,omitempty"`
}

// Batch is what one input changed.
type Batch struct {
	Saved  Saved
	Events []play.Event
	// Descriptions are those of the plays opened, by play id.
	Descriptions map[string]Description
	// UserNames are the names seen, by Jellyfin user id.
	UserNames map[string]string
	Payloads  []Payload
	// Grouping is how a play closed here joins the one it resumes.
	Grouping play.Grouping
}

// Status is the state of a server's connection (docs/ARCHITECTURE.md 5.1).
type Status string

// The states.
const (
	Connecting         Status = "connecting"
	Subscribed         Status = "subscribed"
	Degraded           Status = "degraded"
	Down               Status = "down"
	Backoff            Status = "backoff"
	Upgrading          Status = "upgrading"
	Restarting         Status = "restarting"
	CredentialRejected Status = "credential_rejected" //nolint:gosec // G101: a state name
)

// Change is a connection entering a state.
type Change struct {
	Status Status
	// Outcome is that of the failure that led there; empty for none.
	Outcome string
	At      time.Time
}
