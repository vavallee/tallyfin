package ingest_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
)

// The tests of this file's users run under testing/synctest with a server and a
// store in memory, so an hour takes no time.

func down(outcome upstream.Outcome) error { return &outbound.Error{Upstream: 1, Outcome: outcome} }

type message struct {
	event jellyfin.Event
	err   error
}

type stream struct {
	messages chan message
	closed   bool
	owner    *remote
}

func (s *stream) Next(ctx context.Context) (jellyfin.Event, error) {
	select {
	case m := <-s.messages:
		return m.event, m.err
	case <-ctx.Done():
		return jellyfin.Event{}, ctx.Err()
	}
}

func (s *stream) Close() error {
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	s.closed = true
	return nil
}

// remote is a Jellyfin server in memory. A playing session checks in whenever
// it is read.
type remote struct {
	t     *testing.T
	began time.Time

	mu                        sync.Mutex
	playing                   []string // item ids, one session each
	pingErr, pollErr, dialErr error
	streams                   []*stream
	polls                     []time.Time
	pings, dials              int
	pingTimes, dialTimes      []time.Time
	how                       string
	stops                     []string
	messages                  []string
	stopErr                   error
	honourStop                bool // a stop request ends the play
}

func (r *remote) Stop(_ context.Context, session string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopErr != nil {
		return r.stopErr
	}
	r.stops = append(r.stops, session)
	if r.honourStop {
		r.playing = nil
	}
	return nil
}

func (r *remote) Message(_ context.Context, session, header, text string, _ time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, session+"|"+header+"|"+text)
	return nil
}

func newRemote(t *testing.T) *remote { return &remote{t: t, began: time.Now()} }

func (r *remote) Ping(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pings++
	r.pingTimes = append(r.pingTimes, time.Now())
	return r.pingErr
}

func (r *remote) Sessions(context.Context) ([]jellyfin.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.polls = append(r.polls, time.Now())
	if r.pollErr != nil {
		return nil, r.pollErr
	}
	return r.snapshot(), nil
}

func (r *remote) Subscribe(context.Context, time.Duration) (ingest.Stream, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dials++
	r.dialTimes = append(r.dialTimes, time.Now())
	if r.dialErr != nil {
		return nil, r.dialErr
	}
	s := &stream{messages: make(chan message, 64), owner: r}
	r.streams = append(r.streams, s)
	return s, nil
}

func sessionID(item string) string { return "session-" + item }

// snapshot is what the server shows now. The caller holds mu.
func (r *remote) snapshot() []jellyfin.Session {
	r.t.Helper()
	docs := []map[string]any{}
	for _, item := range r.playing {
		docs = append(docs, map[string]any{
			"Id": sessionID(item), "UserId": "user-" + item, "UserName": "name-" + item, "DeviceId": "device-" + item,
			"RemoteEndPoint":      "192.0.2.9",
			"LastPlaybackCheckIn": time.Now().UTC().Format(time.RFC3339Nano),
			"PlayState": map[string]any{
				"PlayMethod": r.methodOrDefault(), "PositionTicks": time.Since(r.began).Nanoseconds() / 100,
			},
			"NowPlayingItem": map[string]any{
				"Id": item, "Name": "Item " + item, "Type": "Movie", "RunTimeTicks": (3 * time.Hour).Nanoseconds() / 100,
			},
		})
	}
	body, err := json.Marshal(docs)
	if err != nil {
		panic(err)
	}
	sessions, err := jellyfin.DecodeSessions(body)
	if err != nil {
		panic(err)
	}
	return sessions
}

func (r *remote) methodOrDefault() string {
	if r.how == "" {
		return "DirectPlay"
	}
	return r.how
}

// method changes how every playing session is streamed.
func (r *remote) method(m string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.how = m
}

func (r *remote) play(items ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.playing = items
}

func (r *remote) fail(ping, poll, dial error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pingErr, r.pollErr, r.dialErr = ping, poll, dial
}

// unreachable makes every call fail and drops the websocket.
func (r *remote) unreachable(outcome upstream.Outcome) {
	r.fail(down(outcome), down(outcome), down(outcome))
	r.drop()
}

func (r *remote) send(m message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n := len(r.streams); n > 0 && !r.streams[n-1].closed {
		r.streams[n-1].messages <- m
	}
}

func (r *remote) push() {
	r.mu.Lock()
	sessions := r.snapshot()
	r.mu.Unlock()
	r.send(message{event: jellyfin.Event{Type: jellyfin.MessageSessions, Sessions: sessions}})
}

func (r *remote) drop() { r.send(message{err: down(upstream.Unavailable)}) }

type counts struct{ pings, dials, polls int }

func (r *remote) counts() counts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return counts{r.pings, r.dials, len(r.polls)}
}

func (r *remote) open() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.streams {
		if !s.closed {
			n++
		}
	}
	return n
}

// memory is the store of one process, which keeps what each save wrote.
type memory struct {
	mu       sync.Mutex
	saved    ingest.Saved
	events   []play.Event
	payloads []ingest.Payload
	history  []ingest.Change
	saveErr  error
	leases   int
	grouping play.Grouping
}

func (m *memory) Lease(context.Context, int64) (ingest.Lease, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.leases++
	return m, true, nil
}

func (m *memory) Load(context.Context) (ingest.Saved, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saved, nil
}

func (m *memory) Save(_ context.Context, batch ingest.Batch) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.saveErr; err != nil {
		m.saveErr = nil
		return err
	}
	// Through JSON, as the database keeps it.
	body, err := json.Marshal(batch.Saved)
	if err != nil {
		return err
	}
	m.saved = ingest.Saved{}
	if err := json.Unmarshal(body, &m.saved); err != nil {
		return err
	}
	m.events = append(m.events, batch.Events...)
	m.grouping = batch.Grouping
	m.payloads = append(m.payloads, batch.Payloads...)
	return nil
}

func (m *memory) Connected(_ context.Context, change ingest.Change) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.history = append(m.history, change)
	return nil
}

func (m *memory) Release() {}

func (m *memory) open() []play.Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.saved.State.Open)
}

func (m *memory) ofKind(kind play.EventKind) []play.Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []play.Instance
	for _, e := range m.events {
		if e.Kind == kind {
			out = append(out, e.Play)
		}
	}
	return out
}

func (m *memory) states() []ingest.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ingest.Status, len(m.history))
	for i, c := range m.history {
		out[i] = c.Status
	}
	return out
}

// list is the configured servers.
type list struct {
	mu  sync.Mutex
	all map[int64]servers.Server
}

func oneServer() *list {
	return &list{all: map[int64]servers.Server{1: {ID: 1, UpstreamID: 10}}}
}

func (l *list) List(context.Context) ([]servers.Server, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Collect(maps.Values(l.all)), nil
}

func (l *list) Get(_ context.Context, id int64) (servers.Server, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.all[id]
	if !ok {
		return servers.Server{}, servers.ErrNotFound
	}
	return s, nil
}

func (l *list) set(s servers.Server) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all[s.ID] = s
}

func (l *list) remove(id int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.all, id)
}

// excluder answers from a function; nil excludes nothing.
type excluder struct {
	mu     sync.Mutex
	answer func(userID string) (bool, error)
}

func (e *excluder) Excluded(_ context.Context, _ int64, userID, _ string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.answer == nil {
		return false, nil
	}
	return e.answer(userID)
}

func (e *excluder) set(answer func(string) (bool, error)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answer = answer
}

type rig struct {
	remote   *remote
	store    *memory
	servers  *list
	excluder *excluder
	service  *ingest.Service
	ids      atomic.Int64
	// connected are the upstream ids connections were made to.
	mu        sync.Mutex
	connected []int64
}

func (r *rig) upstreams() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.connected)
}

// start runs a service in the test's bubble until the test ends.
func start(t *testing.T, tune func(*ingest.Config)) *rig {
	t.Helper()
	r := &rig{remote: newRemote(t), store: &memory{}, servers: oneServer(), excluder: &excluder{}}
	r.run(t, tune)
	return r
}

// run starts a service on the rig, which may already have had one.
func (r *rig) run(t *testing.T, tune func(*ingest.Config)) {
	t.Helper()
	cfg := ingest.Config{
		Servers: r.servers, Store: r.store, Excluder: r.excluder, InstallID: "tallyfin",
		Logger: slog.New(slog.DiscardHandler), KeepAddresses: true,
		NewID: func() string { return strconv.FormatInt(r.ids.Add(1), 10) },
		Connect: func(s servers.Server) ingest.Connection {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.connected = append(r.connected, s.UpstreamID)
			return r.remote
		},
	}
	if tune != nil {
		tune(&cfg)
	}
	r.service = ingest.New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.service.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}
