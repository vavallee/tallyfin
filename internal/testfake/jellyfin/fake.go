// Package jellyfinfake is a Jellyfin server for tests, driven by scripted
// timelines, with fault injection. It is written from the documented wire
// format; recorded behaviour arrives as fixtures (docs/ROADMAP.md 3).
package jellyfinfake

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"time"
)

// APIKey is the key the fake accepts. It is not a secret.
const APIKey = "fake-jellyfin-api-key-not-a-secret" //nolint:gosec // G101: made up, for the fake

// Version is the server version the fake imitates.
type Version string

// One version of each supported line.
const (
	V1011 Version = "10.11.11"
	V12   Version = "12.4.0"
)

// Item is a media item. Library, Series, Season and Album are ids.
type Item struct {
	ID, Name, Type        string
	Runtime               time.Duration
	Library               string
	Series, Season, Album string
	Index, ParentIndex    int
	ExtraType             string
	Path                  string
	ProviderIDs           map[string]string
	Created, Saved        time.Time
	Sources               []Source
}

// Source is one file of an item, with its video track.
type Source struct {
	ID, Container, VideoCodec string
	Size                      int64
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
	// Recorded is a recorded GET /Sessions answer: served from here on, and
	// pushed to subscribers.
	Recorded json.RawMessage
}

// FaultKind is a way the server fails.
type FaultKind string

// The faults.
const (
	Drop         FaultKind = "drop"         // close the connection without an answer
	Unauthorized FaultKind = "unauthorized" // 401
	Unavailable  FaultKind = "unavailable"  // 503
	ServerError  FaultKind = "server-error" // 500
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
	Body   []byte
}

// Options configure a Fake.
type Options struct {
	Version Version          // V12 when empty
	State   State            // what it holds at the start
	Now     func() time.Time // for the times in documents
}

// Fake is a running server.
type Fake struct {
	version Version
	now     func() time.Time
	server  *httptest.Server

	mu        sync.Mutex
	state     State
	timeline  []Step
	faults    []Fault
	requests  []Request
	documents map[string][]byte // replayed recordings, by route
	sockets   []*socket
	received  []string
	changed   chan struct{} // closed and replaced when a socket subscribes
	signIns   signIns
}

// New starts a fake on loopback. Close it when done.
func New(opts Options) *Fake {
	f := &Fake{
		version: cmp.Or(opts.Version, V12), now: opts.Now, state: opts.State,
		documents: map[string][]byte{}, changed: make(chan struct{}),
		signIns: signIns{tokens: map[string]bool{}, quick: map[string]*quickConnect{}},
	}
	if f.now == nil {
		f.now = time.Now
	}
	f.server = httptest.NewServer(f.routes())
	return f
}

// Close stops the server.
func (f *Fake) Close() {
	f.closeSockets()
	f.server.Close()
}

// URL is the server's base URL.
func (f *Fake) URL() string { return f.server.URL }

// Set replaces the parts of the state that are not nil and, when sessions are
// among them, sends them to subscribers.
func (f *Fake) Set(ctx context.Context, state State) error {
	f.mu.Lock()
	replace(&f.state.Sessions, state.Sessions)
	replace(&f.state.Users, state.Users)
	replace(&f.state.Items, state.Items)
	replace(&f.state.Libraries, state.Libraries)
	f.mu.Unlock()
	if state.Sessions == nil {
		return nil
	}
	message, err := f.sessionsMessage()
	if err != nil {
		return err
	}
	return f.Send(ctx, message)
}

func replace[T any](held *[]T, next []T) {
	if next != nil {
		*held = slices.Clone(next)
	}
}

// Script sets the timeline that Advance walks.
func (f *Fake) Script(steps ...Step) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.timeline = slices.Clone(steps)
}

// Advance applies the next step and returns its offset; false when the
// timeline has ended. Nothing happens on its own, so a test moves its clock by
// the offsets and stays deterministic.
func (f *Fake) Advance(ctx context.Context) (time.Duration, bool, error) {
	f.mu.Lock()
	if len(f.timeline) == 0 {
		f.mu.Unlock()
		return 0, false, nil
	}
	step := f.timeline[0]
	f.timeline = f.timeline[1:]
	f.mu.Unlock()
	if step.Fault != nil {
		f.Inject(*step.Fault)
	}
	err := f.Set(ctx, step.State)
	if step.Recorded != nil {
		err = errors.Join(err, f.sendRecorded(ctx, step.Recorded))
	}
	if step.Message != nil {
		err = errors.Join(err, f.Send(ctx, step.Message))
	}
	return step.At, true, err
}

func (f *Fake) sendRecorded(ctx context.Context, sessions []byte) error {
	f.SetDocument("GET /Sessions", sessions)
	message, err := f.sessionsMessage()
	if err != nil {
		return err
	}
	return f.Send(ctx, message)
}

// Inject adds a fault. A Drop on the websocket also closes what is open.
func (f *Fake) Inject(fault Fault) {
	f.mu.Lock()
	f.faults = append(f.faults, fault)
	f.mu.Unlock()
	if fault.Kind == Drop && (fault.Route == "" || fault.Route == socketRoute) {
		f.closeSockets()
	}
}

// Clear removes every fault.
func (f *Fake) Clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults = nil
}

// take returns the fault that applies to a request now, using up one of its
// times.
func (f *Fake) take(route string) (Fault, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, fault := range f.faults {
		if fault.Kind == Silence || fault.Route != "" && fault.Route != route {
			continue
		}
		if fault.Times == 1 {
			f.faults = slices.Delete(f.faults, i, i+1)
		} else if fault.Times > 1 {
			f.faults[i].Times--
		}
		return fault, true
	}
	return Fault{}, false
}

func (f *Fake) silent() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.faults, func(fault Fault) bool { return fault.Kind == Silence })
}

// Requests are those received, in order.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// Count is how many requests a route has received.
func (f *Fake) Count(route string) int {
	n := 0
	for _, r := range f.Requests() {
		if r.Route == route {
			n++
		}
	}
	return n
}

// SetDocument serves body for a data route instead of the state, for replaying
// a recording.
func (f *Fake) SetDocument(route string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.documents[route] = bytes.Clone(body)
}
