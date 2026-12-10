package ingest

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

// input applies one input to the rules and stores the result in one
// transaction. A failure to store leaves the worker's state as it was, and the
// worker ends: what is stored is the truth.
func (w *worker) input(ctx context.Context, in play.Input, s *seen) error {
	_, err := w.inputEvents(ctx, in, s)
	return err
}

// inputEvents is input, and says what the input did to the plays.
func (w *worker) inputEvents(ctx context.Context, in play.Input, s *seen) ([]play.Event, error) {
	now := time.Now()
	grouping, settings := w.grouping(ctx), w.settings()
	settings.ResumeTolerance = grouping.ResumeTolerance
	state, events := play.Apply(w.state, in, now, settings)
	batch := w.batch(state, events, s)
	batch.Grouping = grouping
	if err := w.lease.Save(ctx, batch); err != nil {
		return nil, err
	}
	before := w.described
	w.state, w.last, w.described = state, batch.Saved.Last, batch.Saved.Described
	w.announce(ctx, events, now, before)
	return events, nil
}

func (w *worker) grouping(ctx context.Context) play.Grouping {
	if w.cfg.Grouping != nil {
		return w.cfg.Grouping(ctx)
	}
	return play.Grouping{On: true, ResumeTolerance: play.DefaultSettings().ResumeTolerance}
}

// batch is what the input changed, as stored: without addresses unless they
// are kept, and with the documents the plays need.
func (w *worker) batch(state play.State, events []play.Event, s *seen) Batch {
	if s == nil {
		s = &seen{}
	}
	b := Batch{
		Descriptions: map[string]Description{}, UserNames: s.names,
		Events: w.stored(events),
	}
	last := map[string]Document{}
	for id, d := range w.last {
		last[id] = d
	}
	described := maps.Clone(w.described)
	if described == nil {
		described = map[string]Description{}
	}
	for _, e := range events {
		switch e.Kind {
		case play.Opened:
			b.Descriptions[e.Play.ID] = s.descriptions[e.Play.SessionID]
			described[e.Play.ID] = s.descriptions[e.Play.SessionID]
			b.add(e.Play.ID, s.documents[e.Play.SessionID])
		case play.Rejoined, play.Restreamed:
			b.add(e.Play.ID, s.documents[e.Play.SessionID])
		case play.Closed:
			b.add(e.Play.ID, w.last[e.Play.ID])
			delete(last, e.Play.ID)
			delete(described, e.Play.ID)
		}
	}
	for _, p := range state.Open {
		if d, ok := s.documents[p.SessionID]; ok && len(d.Body) > 0 {
			last[p.ID] = d
		}
	}
	b.Saved = Saved{State: w.persistable(state), Last: last, Described: described}
	return b
}

// add stores a document with a play, if there is one.
func (b *Batch) add(playID string, d Document) {
	if len(d.Body) > 0 {
		b.Payloads = append(b.Payloads, Payload{PlayID: playID, Document: d})
	}
}

// persistable is the state without what is not stored: the addresses, unless
// kept, and the private addresses that many users share, which are worked out
// again from every snapshot.
func (w *worker) persistable(state play.State) play.State {
	state.SharedAddresses = nil
	state.Open = w.withoutAddresses(state.Open)
	state.Held = w.withoutAddresses(state.Held)
	state.Rejoinable = w.withoutAddresses(state.Rejoinable)
	return state
}

func (w *worker) withoutAddresses(plays []play.Instance) []play.Instance {
	if w.cfg.KeepAddresses {
		return plays
	}
	out := slices.Clone(plays)
	for i := range out {
		out[i].RemoteAddress = ""
	}
	return out
}

func (w *worker) stored(events []play.Event) []play.Event {
	if w.cfg.KeepAddresses {
		return events
	}
	out := slices.Clone(events)
	for i := range out {
		out[i].Play.RemoteAddress = ""
	}
	return out
}
