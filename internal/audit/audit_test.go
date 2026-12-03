package audit_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

var _ outbound.Events = audit.Upstreams{}

var at = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func recorder(t *testing.T) *audit.Recorder {
	t.Helper()
	return audit.NewRecorder(store.NewAudit(testdb.New(t)), nil, func() time.Time { return at })
}

func all(t *testing.T, r *audit.Recorder) []audit.Event {
	t.Helper()
	events, err := r.List(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestRecorder_StampsTheTime(t *testing.T) {
	r := recorder(t)

	r.Record(t.Context(), audit.Event{Action: "auth.sign_in", Outcome: audit.Success, AccountID: 7})

	got := all(t, r)
	if len(got) != 1 || !got[0].Occurred.Equal(at) || got[0].AccountID != 7 || got[0].Action != "auth.sign_in" {
		t.Errorf("events = %+v", got)
	}
}

// A request that is ending must still be recorded.
func TestRecorder_WritesAfterTheCallerGaveUp(t *testing.T) {
	r := recorder(t)
	gone, cancel := context.WithCancel(t.Context())
	cancel()

	r.Record(gone, audit.Event{Action: "x", Outcome: audit.Success})

	if got := all(t, r); len(got) != 1 {
		t.Errorf("events = %+v", got)
	}
}

type broken struct{ audit.Store }

func (broken) AppendEvent(context.Context, audit.Event) error { return errors.New("disk full") }

func TestRecorder_LogsWhatItCouldNotWrite(t *testing.T) {
	var log bytes.Buffer
	r := audit.NewRecorder(broken{}, slog.New(slog.NewTextHandler(&log, nil)), nil)

	r.Record(t.Context(), audit.Event{Action: "token.created", Outcome: audit.Success, AccountID: 3, RequestID: "req-1"})

	for _, want := range []string{"level=ERROR", "audit event not written", "token.created", "disk full", "req-1"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q: %s", want, log.String())
		}
	}
	var none *audit.Recorder
	none.Record(t.Context(), audit.Event{}) // must not panic
}

func TestAudit_SettingChangeRecordsKeyNotValue(t *testing.T) {
	r := recorder(t)
	changes := map[string]string{"smtp_password": "hunter2-value", "public_url": "https://private.example"}

	r.Record(t.Context(), audit.SettingsChanged(audit.Event{AccountID: 1, Method: "session"}, changes))

	got := all(t, r)
	if len(got) != 1 || got[0].Action != audit.SettingsChange || got[0].Target != "public_url, smtp_password" ||
		got[0].Outcome != audit.Success || got[0].AccountID != 1 {
		t.Fatalf("events = %+v", got)
	}
	for _, value := range changes {
		if strings.Contains(got[0].Target, value) {
			t.Errorf("the value %q is recorded", value)
		}
	}
}

// registry holds one upstream whose address no policy allows.
type registry struct{}

func (registry) Upstream(_ context.Context, id int64) (upstream.Record, error) {
	return upstream.Record{
		ID: id, Kind: "jellyfin", BaseURL: "http://169.254.169.254", AddressPolicy: netpolicy.OperatorService,
	}, nil
}
func (registry) LoadState(context.Context, int64) (upstream.State, error) {
	return upstream.State{}, nil
}
func (registry) SaveState(context.Context, int64, upstream.State) error { return nil }

func TestAudit_RefusedDialRecorded(t *testing.T) {
	r := recorder(t)
	secrets, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	macs, err := mac.NewRing(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	manager, err := outbound.NewManager(outbound.ManagerConfig{
		Registry: registry{}, States: registry{}, Secrets: secrets, MACs: macs, Events: audit.Upstreams{Recorder: r},
		Version: "test", InstallID: "test",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, doErr := manager.Do(t.Context(), 9, outbound.Request{Path: "/System/Info"})

	got := all(t, r)
	if outbound.OutcomeOf(doErr) != upstream.Refused || len(got) != 1 || got[0].Action != audit.UpstreamAddressRefused ||
		got[0].Target != "upstream 9" || got[0].Outcome != audit.Refused {
		t.Errorf("error %v, events %+v", doErr, got)
	}
}
