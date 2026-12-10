package ingest

import (
	"context"
	"fmt"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/live"
)

const (
	// defaultRefresh is how often a play that only moved on is announced, when
	// no setting says otherwise.
	defaultRefresh = 5 * time.Second
	// stopGrace is how long a play may go on after a stop was asked of its
	// client before the stop is said to have been ignored.
	stopGrace = 15 * time.Second
	// messageShown is how long a message to a viewer stays on the screen.
	messageShown = 10 * time.Second
)

// The types of the events announced.
const (
	EventOpened        = "play.opened"
	EventUpdated       = "play.updated"
	EventClosed        = "play.closed"
	EventStopRequested = "play.stop_requested"
	EventStopIgnored   = "play.stop_ignored"
)

// command is work another goroutine asks of the worker, run on the worker's
// goroutine so that it never races with an input. The error run returns ends
// the worker; what the caller is told is kept by the closure.
type command struct {
	run  func(context.Context) error
	done chan struct{}
}

// command runs fn on the worker. fn returns what the caller is told and, apart
// from that, an error that ends the worker.
func (w *worker) command(ctx context.Context, fn func(context.Context) (reply, fatal error)) error {
	var reply error
	c := command{done: make(chan struct{})}
	c.run = func(ctx context.Context) error {
		defer close(c.done)
		var fatal error
		reply, fatal = fn(ctx)
		return fatal
	}
	select {
	case w.commands <- c:
	case <-w.finished:
		return ErrNotHeld
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-c.done:
		return reply
	case <-ctx.Done():
		return ctx.Err()
	}
}

// activity is the open plays as live activity shows them.
func (w *worker) activity() []Activity {
	open := make([]Activity, len(w.state.Open))
	for i, p := range w.state.Open {
		open[i] = Activity{Server: w.id, Play: p, Description: w.described[p.ID], Last: w.last[p.ID],
			StopRequested: w.stopAsked[p.ID]}
	}
	return open
}

// stop asks the client of an open play to stop.
func (w *worker) stop(ctx context.Context, playID, message string) error {
	var open *play.Instance
	for i := range w.state.Open {
		if w.state.Open[i].ID == playID {
			open = &w.state.Open[i]
		}
	}
	if open == nil {
		return ErrNoPlay
	}
	if message != "" {
		if err := w.conn.Message(ctx, open.SessionID, "Tallyfin", message, messageShown); err != nil {
			w.cfg.Logger.Warn("a message could not be shown", "server", w.id, "error", err)
		}
	}
	if err := w.conn.Stop(ctx, open.SessionID); err != nil {
		return fmt.Errorf("the client could not be asked to stop: %w", err)
	}
	now := time.Now()
	w.stopAsked[playID] = now
	w.say(EventStopRequested, *open, w.described)
	w.publish()
	return nil
}

// announce tells the broker what an input did: each change at once, and the
// plays that only moved on at most once for each refresh interval.
func (w *worker) announce(ctx context.Context, events []play.Event, now time.Time, before map[string]Description) {
	if w.cfg.Broker == nil {
		return
	}
	told := map[string]bool{}
	for _, e := range events {
		told[e.Play.ID] = true
		switch e.Kind {
		case play.Opened:
			w.announced[e.Play.ID] = now
			w.say(EventOpened, e.Play, w.described)
		case play.Closed:
			delete(w.announced, e.Play.ID)
			delete(w.stopAsked, e.Play.ID)
			delete(w.stopSaid, e.Play.ID)
			w.say(EventClosed, e.Play, before)
		default:
			w.announced[e.Play.ID] = now
			w.say(EventUpdated, e.Play, w.described)
		}
	}
	refresh := defaultRefresh
	if w.cfg.Refresh != nil {
		if configured := w.cfg.Refresh(ctx); configured > 0 {
			refresh = configured
		}
	}
	for _, p := range w.state.Open {
		switch asked := w.stopAsked[p.ID]; {
		case !asked.IsZero() && !w.stopSaid[p.ID] && now.Sub(asked) >= stopGrace:
			w.stopSaid[p.ID] = true
			w.say(EventStopIgnored, p, w.described)
		case !told[p.ID] && now.Sub(w.announced[p.ID]) >= refresh:
			w.announced[p.ID] = now
			w.say(EventUpdated, p, w.described)
		}
	}
}

func (w *worker) say(kind string, p play.Instance, described map[string]Description) {
	w.cfg.Broker.Publish(live.Event{
		Type: kind, Server: w.id, User: p.UserID, Play: p.ID,
		Data: Activity{Server: w.id, Play: p, Description: described[p.ID], StopRequested: w.stopAsked[p.ID]},
	})
}
