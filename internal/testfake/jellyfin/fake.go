// Package jellyfinfake is a Jellyfin server for tests, driven by scripted
// timelines, with fault injection. It is written from the documented wire
// format; recorded behaviour arrives as fixtures (docs/ROADMAP.md 3).
package jellyfinfake

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"
)

// APIKey is the key the fake accepts. It is not a secret.
const APIKey = "fake-jellyfin-api-key-not-a-secret"

// Version is the server version the fake imitates.
type Version string

// One version of each supported line.
const (
	V1010 Version = "10.10.7"
	V1011 Version = "10.11.11"
	V12   Version = "12.4.0"
)

// Item is a media item.
type Item struct {
	ID, Name, Type string
	Runtime        time.Duration
}

// Session is a client of the server; with an Item, it is playing it.
type Session struct {
	UserID, User, Client, Device, DeviceID, Address string
	Item                                            *Item
	Position                                        time.Duration
	Paused, Transcoding                             bool
}

// User is an account on the server.
type User struct {
	ID, Name, Password string
	Admin              bool
}

// Library is a virtual folder.
type Library struct {
	ID, Name, CollectionType string
	Locations                []string
}

// State is what the server holds. A nil field of a Step leaves it as it was.
type State struct {
	Sessions  []Session
	Users     []User
	Items     []Item
	Libraries []Library
}

// Step is one moment of a timeline: At is its offset from the start.
type Step struct {
	At time.Duration
	State
	Fault   *Fault
	Message json.RawMessage // sent to websocket subscribers as written
}

// FaultKind is a way the server fails.
type FaultKind string

// The faults.
const (
	Drop         FaultKind = "drop"         // close the connection without an answer
	Unauthorized FaultKind = "unauthorized" // 401
	Unavailable  FaultKind = "unavailable"  // 503
	Oversize     FaultKind = "oversize"     // a body of Bytes bytes
	Redirect     FaultKind = "redirect"     // 302 to Location
	StartupPage  FaultKind = "startup-page" // the page of a first-boot migration
	Silence      FaultKind = "silence"      // the websocket stays open and says nothing
)

// RefusedAddress is where a redirect leads unless told otherwise: an address
// no outbound policy allows.
const RefusedAddress = "http://169.254.169.254/"

// Fault is an injected failure.
type Fault struct {
	Kind     FaultKind
	Route    string // such as "GET /Sessions"; every route when empty
	Times    int    // how often; until Clear when zero
	Bytes    int
	Location string
}

// Request is one request the fake received.
type Request struct {
	Route  string // the pattern, "" when none matched
	Method string
	Path   string
	Query  url.Values
	Header http.Header
}

// Options configure a Fake.
type Options struct {
	Version Version          // V12 when empty
	State   State            // what it holds at the start
	Now     func() time.Time // for the times in documents
}

// Fake is a running server.
type Fake struct{}

// New starts a fake on loopback. Close it when done.
func New(opts Options) *Fake { return &Fake{} }

// Close stops the server.
func (f *Fake) Close() {}

// URL is the server's base URL.
func (f *Fake) URL() string { return "http://127.0.0.1:1" }

// Set replaces the parts of the state that are not nil and, when sessions are
// among them, sends them to subscribers.
func (f *Fake) Set(ctx context.Context, state State) error { return nil }

// Script sets the timeline that Advance walks.
func (f *Fake) Script(steps ...Step) {}

// Advance applies the next step and returns its offset; false when the
// timeline has ended.
func (f *Fake) Advance(ctx context.Context) (time.Duration, bool, error) { return 0, false, nil }

// Inject adds a fault.
func (f *Fake) Inject(fault Fault) {}

// Clear removes every fault.
func (f *Fake) Clear() {}

// Send writes bytes to every websocket subscriber as they are.
func (f *Fake) Send(ctx context.Context, message []byte) error { return nil }

// WaitForSubscribers returns when n websockets have sent SessionsStart.
func (f *Fake) WaitForSubscribers(ctx context.Context, n int) error { return nil }

// Requests are those received, in order.
func (f *Fake) Requests() []Request { return nil }

// Count is how many requests a route has received.
func (f *Fake) Count(route string) int { return 0 }

// Received are the websocket messages clients have sent, in order.
func (f *Fake) Received() []string { return nil }

// Approve is the user accepting a Quick Connect code in their own client.
func (f *Fake) Approve(code, userID string) bool { return false }

// Document is the body the fake serves for a data route.
func (f *Fake) Document(route string) ([]byte, error) { return nil, nil }

// SetDocument serves body for a data route instead of the state, for replaying
// a recording.
func (f *Fake) SetDocument(route string, body []byte) {}
