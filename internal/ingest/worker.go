package ingest

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
)

const (
	// pollFloor is the least time between two polls, in every state (decision 3).
	pollFloor = 30 * time.Second
	// sessionsInterval is how often the server pushes sessions that changed.
	sessionsInterval = 5 * time.Second
	// restartWait is how long a server that announced a restart is left alone.
	restartWait = 30 * time.Second
	// probeEvery is how often an upgrading server is asked if it is done.
	probeEvery = 30 * time.Second
	maxBackoff = time.Minute
)

// message is what the websocket delivered.
type message struct {
	event jellyfin.Event
	err   error
}

var errGone = errors.New("the server is no longer configured")

// worker is the one writer of a server's plays. It runs on one goroutine, so
// none of its fields is shared.
type worker struct {
	cfg    Config
	id     int64
	server servers.Server
	conn   Connection
	lease  Lease
	view   func(id int64, v *view)

	state     play.State // in memory, with addresses
	last      map[string]Document
	described map[string]Description // of the open plays

	commands chan command
	finished chan struct{} // closed when run has returned
	// announced is when each open play was last announced; stopAsked when a
	// stop was asked of it; stopSaid the plays whose stop was said ignored.
	announced, stopAsked map[string]time.Time
	stopSaid             map[string]bool

	reconcile time.Duration
	status    Status
	outcome   string // of the last failure

	stream       Stream
	inbox        chan message
	endStream    func()
	synced       bool // a snapshot has come since the stream opened
	pollOK       bool
	wasUp        bool
	rejected     bool
	upgrading    bool
	restartUntil time.Time
	attempts     int

	nextPoll, nextDial, nextProbe time.Time
	lastPoll, lastPing            time.Time
}

func newWorker(cfg Config, server servers.Server, lease Lease, view func(int64, *view)) *worker {
	reconcile := cfg.Reconcile
	if reconcile <= 0 {
		reconcile = time.Minute
	}
	return &worker{
		cfg: cfg, id: server.ID, server: server, conn: cfg.Connect(server), lease: lease, view: view,
		reconcile: max(reconcile, pollFloor), status: Connecting, last: map[string]Document{},
		described: map[string]Description{}, commands: make(chan command), finished: make(chan struct{}),
		announced: map[string]time.Time{}, stopAsked: map[string]time.Time{}, stopSaid: map[string]bool{},
	}
}

// run works until ctx ends or a write fails. It leaves open plays open: the
// next process, or the next start of this one, takes them up.
func (w *worker) run(ctx context.Context) error {
	defer w.closeStream()
	if err := w.resume(ctx); err != nil {
		return err
	}
	now := time.Now()
	w.nextPoll, w.nextDial = now, now
	for {
		timer := time.NewTimer(time.Until(w.wake()))
		var err error
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case m := <-w.inbox:
			err = w.message(ctx, m)
		case c := <-w.commands:
			err = c.run(ctx)
		case <-timer.C:
			err = w.due(ctx)
		}
		timer.Stop()
		if err == nil {
			err = w.settle(ctx)
		}
		if err != nil {
			return err
		}
	}
}

func (w *worker) resume(ctx context.Context) error {
	saved, err := w.lease.Load(ctx)
	if err != nil {
		return err
	}
	w.state, w.last = saved.State, saved.Last
	if w.last == nil {
		w.last = map[string]Document{}
	}
	if w.described = saved.Described; w.described == nil {
		w.described = map[string]Description{}
	}
	w.state, _ = play.Apply(w.state, play.TallyfinStarted{}, time.Now(), w.settings())
	return nil
}

func (w *worker) settings() play.Settings {
	s := play.DefaultSettings()
	s.ReconcileInterval, s.OwnDeviceID, s.LocalSubnets = w.reconcile, w.cfg.InstallID, w.server.LocalSubnets
	s.NewID = w.cfg.NewID
	if t := w.server.Thresholds; t.MaxResumePct > 0 {
		s.Thresholds = play.Thresholds{
			MinResumePct: t.MinResumePct, MaxResumePct: t.MaxResumePct,
			MinResumeDuration:  time.Duration(t.MinResumeDurationSeconds) * time.Second,
			MinAudiobookResume: time.Duration(t.MinAudiobookResume) * time.Minute,
			MaxAudiobookResume: time.Duration(t.MaxAudiobookResume) * time.Minute,
			TrackPercent:       s.Thresholds.TrackPercent,
		}
	}
	return s
}

// connectable says whether the websocket may be opened now.
func (w *worker) connectable(now time.Time) bool {
	return w.stream == nil && !w.rejected && !w.upgrading && !now.Before(w.restartUntil)
}

// wake is when the worker next has something to do.
func (w *worker) wake() time.Time {
	at := w.nextPoll
	if w.connectable(w.nextDial) && w.nextDial.Before(at) {
		at = w.nextDial
	}
	if w.upgrading && w.nextProbe.Before(at) {
		at = w.nextProbe
	}
	return at
}

// due does what is due.
func (w *worker) due(ctx context.Context) error {
	now := time.Now()
	if w.upgrading && !now.Before(w.nextProbe) {
		w.probe(ctx, now)
	}
	if w.connectable(now) && !now.Before(w.nextDial) {
		w.connect(ctx, now)
	}
	if !now.Before(w.nextPoll) {
		return w.tick(ctx, now)
	}
	return nil
}

// tick is the reconcile interval: a poll when the server may be asked, or the
// word that it could not be (C20).
func (w *worker) tick(ctx context.Context, now time.Time) error {
	if err := w.refresh(ctx); err != nil {
		return err
	}
	if w.rejected || w.upgrading || now.Before(w.restartUntil) {
		w.nextPoll = now.Add(w.reconcile)
		return w.input(ctx, play.Unreachable{}, nil)
	}
	return w.poll(ctx, now)
}

func (w *worker) poll(ctx context.Context, now time.Time) error {
	if wait := w.lastPoll.Add(pollFloor).Sub(now); wait > 0 {
		w.nextPoll = now.Add(wait)
		return nil
	}
	w.lastPoll = now
	w.nextPoll = now.Add(w.reconcile)
	sessions, err := w.conn.Sessions(ctx)
	if err != nil {
		w.pollOK = false
		w.fail(ctx, err, now)
		if w.stream == nil {
			return w.input(ctx, play.Unreachable{}, nil)
		}
		return nil
	}
	w.pollOK, w.wasUp = true, true
	return w.snapshot(ctx, sessions, "poll", false)
}

// refresh reads the server's settings again, and moves to a new connection
// when the address or the credential was changed (CredentialRejected ends only
// so).
func (w *worker) refresh(ctx context.Context) error {
	current, err := w.cfg.Servers.Get(ctx, w.id)
	switch {
	case errors.Is(err, servers.ErrNotFound):
		return errGone
	case err != nil:
		w.cfg.Logger.Warn("the server could not be read", "server", w.id, "error", err)
		return nil
	}
	changed := current.UpstreamID != w.server.UpstreamID
	w.server = current
	if changed {
		w.closeStream()
		w.conn = w.cfg.Connect(current)
		now := time.Now()
		w.rejected, w.upgrading, w.pollOK, w.attempts = false, false, false, 0
		w.nextDial, w.nextPoll = now, now
	}
	return nil
}

// fail notes why a call failed and what it says of the server.
func (w *worker) fail(ctx context.Context, err error, now time.Time) {
	outcome := outbound.OutcomeOf(err)
	w.outcome = string(outcome)
	switch outcome {
	case upstream.CredentialRejected:
		w.rejected = true
		w.closeStream()
	case upstream.ServerUpgrading:
		w.startUpgrading(now)
	case upstream.RateLimited, upstream.Unavailable:
		// Only the public information tells an upgrading server from one that
		// refuses (ROADMAP.md V12). Without a connection the next try asks it.
		if w.stream != nil && now.Sub(w.lastPing) >= pollFloor {
			w.ask(ctx, now)
		}
	}
	w.cfg.Logger.Warn("a server call failed", "server", w.id, "outcome", outcome)
}

func (w *worker) startUpgrading(now time.Time) {
	w.upgrading = true
	w.nextProbe = now.Add(probeEvery)
	w.closeStream()
}

// ask reads the public information. It reports whether the server answered.
func (w *worker) ask(ctx context.Context, now time.Time) bool {
	w.lastPing = now
	err := w.conn.Ping(ctx)
	if err == nil {
		return true
	}
	w.outcome = string(outbound.OutcomeOf(err))
	if outbound.OutcomeOf(err) == upstream.ServerUpgrading {
		w.startUpgrading(now)
	}
	return false
}

// probe asks an upgrading server whether it is done.
func (w *worker) probe(ctx context.Context, now time.Time) {
	w.nextProbe = now.Add(probeEvery)
	if w.ask(ctx, now) {
		w.upgrading = false
		w.nextDial, w.nextPoll = now, now
	}
}

// connect opens the websocket, after asking the public information.
func (w *worker) connect(ctx context.Context, now time.Time) {
	if !w.ask(ctx, now) {
		w.backoff(now)
		return
	}
	stream, err := w.conn.Subscribe(ctx, sessionsInterval)
	if err != nil {
		w.fail(ctx, err, now)
		w.backoff(now)
		return
	}
	w.attach(ctx, stream)
	w.attempts, w.synced = 0, false
	// The first sessions come from a poll, which the floor may put off.
	w.nextPoll = now
}

// backoff schedules the next try, from a second to a minute, jittered downwards.
func (w *worker) backoff(now time.Time) {
	delay := min(maxBackoff, time.Second<<min(w.attempts, 6))
	w.attempts++
	w.nextDial = now.Add(delay/2 + rand.N(delay/2)) //nolint:gosec // G404: jitter
}

// attach reads the stream on its own goroutine.
func (w *worker) attach(ctx context.Context, s Stream) {
	reading, stop := context.WithCancel(context.WithoutCancel(ctx))
	inbox := make(chan message)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			event, err := s.Next(reading)
			select {
			case inbox <- message{event, err}:
			case <-reading.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	w.stream, w.inbox = s, inbox
	w.endStream = func() {
		stop()
		_ = s.Close()
		<-done
	}
}

func (w *worker) closeStream() {
	if w.stream == nil {
		return
	}
	w.endStream()
	w.stream, w.inbox, w.endStream = nil, nil, nil
}

func (w *worker) message(ctx context.Context, m message) error {
	now := time.Now()
	if m.err != nil {
		w.closeStream()
		w.fail(ctx, m.err, now)
		w.attempts = 0
		w.backoff(now)
		return w.input(ctx, play.SocketLost{}, nil)
	}
	switch m.event.Type {
	case jellyfin.MessageSessions:
		w.wasUp = true
		return w.snapshot(ctx, m.event.Sessions, "ws", true)
	case jellyfin.MessageServerRestarting, jellyfin.MessageServerShuttingDown:
		w.closeStream()
		w.restartUntil = now.Add(restartWait)
		w.nextPoll, w.nextDial = w.restartUntil, w.restartUntil
		return w.input(ctx, play.ServerRestarting{}, nil)
	}
	return nil
}

func (w *worker) snapshot(ctx context.Context, sessions []jellyfin.Session, source string, pushed bool) error {
	now := time.Now()
	s := w.read(ctx, sessions, source, now)
	w.synced = true
	return w.input(ctx, play.Snapshot{Sessions: s.sessions, Pushed: pushed}, &s)
}

// settle records a change of the connection's state.
func (w *worker) settle(ctx context.Context) error {
	now := time.Now()
	status := w.derive(now)
	if status != w.status {
		w.status = status
		if status != Connecting {
			change := Change{Status: status, At: now}
			if status != Subscribed {
				change.Outcome = w.outcome
			}
			if err := w.lease.Connected(ctx, change); err != nil {
				return err
			}
		}
	}
	w.publish()
	return nil
}

func (w *worker) derive(now time.Time) Status {
	switch {
	case w.rejected:
		return CredentialRejected
	case now.Before(w.restartUntil):
		return Restarting
	case w.upgrading:
		return Upgrading
	case w.stream != nil && w.synced:
		return Subscribed
	case w.stream != nil:
		return Connecting
	case w.pollOK:
		return Degraded
	case w.wasUp:
		return Down
	case w.attempts > 0:
		return Backoff
	}
	return Connecting
}

func (w *worker) publish() {
	w.view(w.id, &view{status: w.status, header: play.Summarise(w.state.Open), open: w.activity()})
}
