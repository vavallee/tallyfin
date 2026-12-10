package jellyfin_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

// memory is an outbound.Registry and States holding one upstream.
type memory struct {
	mu     sync.Mutex
	record upstream.Record
	state  upstream.State
}

func (m *memory) Upstream(_ context.Context, id int64) (upstream.Record, error) {
	if id != m.record.ID {
		return upstream.Record{}, upstream.ErrNoUpstream
	}
	return m.record, nil
}

func (m *memory) LoadState(context.Context, int64) (upstream.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, nil
}

func (m *memory) SaveState(_ context.Context, _ int64, s upstream.State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = s
	return nil
}

func movie(n uint64) fake.Item {
	return fake.Item{ID: fixture.ID(100 + n), Name: fmt.Sprintf("synthetic movie %d", n), Type: "Movie", Runtime: time.Hour, Saved: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}
}

func playing() fake.Session {
	item := movie(0)
	return fake.Session{
		UserID: fixture.ID(1), User: fixture.UserName(0), Client: "Jellyfin Web", Device: "synthetic device 1",
		DeviceID: fixture.ID(200), Address: "192.0.2.10", Item: &item, Position: time.Minute, Transcoding: true,
	}
}

func full() fake.State {
	return fake.State{
		Sessions:  []fake.Session{playing()},
		Users:     []fake.User{{ID: fixture.ID(1), Name: fixture.UserName(0), Admin: true}},
		Items:     []fake.Item{movie(0), movie(1), movie(2)},
		Libraries: []fake.Library{{ID: fixture.ID(300), Name: "synthetic library 1", CollectionType: "movies", Locations: []string{"/media/synthetic-1"}}},
	}
}

// setup is a client of a fake server, through the real API manager with one
// attempt per request.
func setup(t *testing.T, opts fake.Options, policy string) (*jellyfin.Client, *fake.Fake, *memory) {
	t.Helper()
	f := fake.New(opts)
	t.Cleanup(f.Close)
	c, store := clientOf(t, f.URL(), policy)
	return c, f, store
}

// clientOf is setup for any server.
func clientOf(t *testing.T, base, policy string) (*jellyfin.Client, *memory) {
	t.Helper()
	ring, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	macs, err := mac.NewRing(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := ring.Seal([]byte(fake.APIKey), secretbox.Binding{Type: "jellyfin_api_key", OwnerID: 1})
	if err != nil {
		t.Fatal(err)
	}
	overrides := `{"attempts":1,"rate_per_second":1000,"burst":100` + strings.TrimSuffix(","+policy, ",") + `}`
	store := &memory{record: upstream.Record{ //nolint:gosec // G101: names a credential type
		ID: 1, Kind: "jellyfin", BaseURL: base, AddressPolicy: netpolicy.OperatorService,
		Overrides: []byte(overrides), CredentialType: "jellyfin_api_key", KeyID: sealed.KeyID, Ciphertext: sealed.Ciphertext,
	}}
	manager, err := outbound.NewManager(outbound.ManagerConfig{
		Registry: store, States: store, Secrets: ring, MACs: macs, Version: "1.2.3", InstallID: "install-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return jellyfin.New(manager, 1), store
}

func within(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func expect(t *testing.T, what string, err error, want upstream.Outcome) {
	t.Helper()
	if got := outbound.OutcomeOf(err); got != want {
		t.Errorf("%s: outcome %q (%v), want %q", what, got, err, want)
	}
}
