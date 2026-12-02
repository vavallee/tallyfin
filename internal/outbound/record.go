package outbound

import (
	"context"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
)

// record updates health, breaker and hold after a request, and reports an
// upstream that has just started failing.
func (m *Manager) record(ctx context.Context, t *target, result attempt) {
	outcome := result.verdict.Outcome
	if result.response == nil && ctx.Err() != nil {
		// The caller gave up; that says nothing about the upstream.
		t.entry.mu.Lock()
		t.entry.state.Breaker.Abandon()
		t.entry.mu.Unlock()
		return
	}
	if outcome == upstream.Refused {
		m.cfg.Events.Refused(ctx, t.id)
	}
	if m.update(ctx, t, result) {
		m.cfg.Events.Unhealthy(ctx, t.id, outcome)
	}
}

// update changes and saves the state, and reports whether the upstream entered
// a failure state.
func (m *Manager) update(ctx context.Context, t *target, result attempt) bool {
	now := m.cfg.Clock.Now()
	outcome := result.verdict.Outcome
	t.entry.mu.Lock()
	defer t.entry.mu.Unlock()
	state := &t.entry.state
	wasClosed := state.Breaker.State(now) == upstream.Closed
	rejected := outcome == upstream.CredentialRejected && state.Outcome != upstream.CredentialRejected

	state.Outcome = outcome
	if outcome == upstream.OK || outcome == upstream.NotModified {
		state.LastSuccess = now
	} else {
		state.LastFailure = now
	}
	switch {
	case outcome == upstream.Unavailable:
		state.Breaker.Failure(t.policy, now)
	case result.response != nil: // any other answer shows it is there
		state.Breaker.Success()
	default:
		state.Breaker.Abandon()
	}
	if result.verdict.HoldFor > 0 {
		state.HoldUntil, state.HoldCause = now.Add(result.verdict.HoldFor), outcome
		if outcome == upstream.OK {
			state.HoldCause = upstream.RateLimited
		}
	}
	m.save(ctx, t.id, *state)
	return rejected || wasClosed && state.Breaker.State(now) == upstream.Open
}

// save keeps the state across restarts. A failure is logged and not returned:
// the request it describes has already happened.
func (m *Manager) save(ctx context.Context, id int64, state upstream.State) {
	if err := m.cfg.States.SaveState(context.WithoutCancel(ctx), id, state); err != nil {
		m.cfg.Logger.Error("save upstream state", "upstream", id, "error", err)
	}
}
