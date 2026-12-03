// Package audit records who did what, append-only (docs/ARCHITECTURE.md 3.6).
package audit

import (
	"context"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
)

// Outcomes of an event.
const (
	Success = "success"
	Failure = "failure"
	Refused = "refused"
)

// Actions recorded outside the route table; a route declares its own.
const (
	TokenNewAddress        = "token.new_address"
	PasswordReset          = "account.password_reset" //nolint:gosec // G101: an action name, not a credential
	SettingsChange         = "settings.changed"
	UpstreamAddressRefused = "upstream.address_refused"
)

// Event is one row. Zero fields are unknown or do not apply. No field may hold
// a secret or something a person typed that could be one.
type Event struct {
	ID        int64
	Occurred  time.Time
	AccountID int64
	TokenID   int64
	Method    string // how the actor was known: session, token, password, setup, cli
	Address   netip.Addr
	Action    string
	Target    string
	Outcome   string
	RequestID string
}

// Store keeps events. It has no way to change or remove one.
type Store interface {
	AppendEvent(ctx context.Context, e Event) error
	// Events returns up to limit events older than the one with ID before, or
	// the newest when before is zero, newest first.
	Events(ctx context.Context, before int64, limit int) ([]Event, error)
}

// writeTimeout bounds one write, which happens inside the request it records.
const writeTimeout = 5 * time.Second

// Recorder writes events. A nil Recorder records nothing.
type Recorder struct {
	store Store
	log   *slog.Logger
	now   func() time.Time
}

// NewRecorder returns a Recorder. logger is slog.Default and now is time.Now
// when nil.
func NewRecorder(store Store, logger *slog.Logger, now func() time.Time) *Recorder {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Recorder{store, logger, now}
}

// Record writes an event. What it describes has already happened, so a failure
// to write is logged and not returned, and a caller that has given up does not
// stop the write.
func (r *Recorder) Record(ctx context.Context, e Event) {
	if r == nil {
		return
	}
	e.Occurred = r.now()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	if err := r.store.AppendEvent(ctx, e); err != nil {
		r.log.Error("audit event not written", "action", e.Action, "outcome", e.Outcome,
			"account", e.AccountID, "request_id", e.RequestID, "error", err)
	}
}

// List returns a page of events, newest first.
func (r *Recorder) List(ctx context.Context, before int64, limit int) ([]Event, error) {
	return r.store.Events(ctx, before, limit)
}

// SettingsChanged describes a change of settings by their names. The values,
// which may be secrets, are not taken from changes.
func SettingsChanged(by Event, changes map[string]string) Event {
	by.Action, by.Outcome = SettingsChange, Success
	by.Target = strings.Join(slices.Sorted(maps.Keys(changes)), ", ")
	return by
}

// Upstreams records what the outbound manager reports. It is its Events.
type Upstreams struct{ Recorder *Recorder }

// Refused records a request the address policy stopped.
func (u Upstreams) Refused(ctx context.Context, id int64) {
	u.Recorder.Record(ctx, Event{
		Action: UpstreamAddressRefused, Outcome: Refused, Target: "upstream " + strconv.FormatInt(id, 10),
	})
}

// Unhealthy is for notifications, not the audit log.
func (Upstreams) Unhealthy(context.Context, int64, upstream.Outcome) {}
