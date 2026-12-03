//go:build integration

package jellyfinit

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
)

// memory is the manager's registry and state store, holding one upstream.
type memory struct {
	record upstream.Record

	mu    sync.Mutex
	state upstream.State
}

func (m *memory) Upstream(context.Context, int64) (upstream.Record, error) { return m.record, nil }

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

// manager is the real API manager with the server registered as upstream 1,
// under the default Jellyfin policy.
func (s *server) manager(t *testing.T, key string) *outbound.Manager {
	t.Helper()
	ring, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	macs, err := mac.NewRing(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := ring.Seal([]byte(key), secretbox.Binding{Type: "jellyfin_api_key", OwnerID: 1})
	if err != nil {
		t.Fatal(err)
	}
	store := &memory{record: upstream.Record{ //nolint:gosec // G101: names a credential type
		ID: 1, Kind: "jellyfin", BaseURL: s.base, AddressPolicy: netpolicy.OperatorService,
		CredentialType: "jellyfin_api_key", KeyID: sealed.KeyID, Ciphertext: sealed.Ciphertext,
	}}
	manager, err := outbound.NewManager(outbound.ManagerConfig{
		Registry: store, States: store, Secrets: ring, MACs: macs, Version: "0.0.0", InstallID: "it-tallyfin",
	})
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func within(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	t.Cleanup(cancel)
	return ctx
}
