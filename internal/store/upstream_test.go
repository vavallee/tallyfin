package store_test

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

var (
	_ outbound.Registry = (*store.Upstreams)(nil)
	_ outbound.States   = (*store.Upstreams)(nil)
)

func baseURL(t *testing.T, raw string) netpolicy.URL {
	t.Helper()
	u, err := netpolicy.ParseURL(raw, netpolicy.OperatorService)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func createUpstream(t *testing.T, upstreams *store.Upstreams) int64 {
	t.Helper()
	id, err := upstreams.Create(t.Context(), "jellyfin", baseURL(t, "http://jellyfin.invalid:8096"),
		netpolicy.OperatorService, []byte(`{"concurrency":1}`))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return id
}

func TestUpstreams_CreateAndReadBack(t *testing.T) {
	upstreams := store.NewUpstreams(testdb.New(t))
	id := createUpstream(t, upstreams)

	got, err := upstreams.Upstream(t.Context(), id)

	if err != nil || got.ID != id || got.Kind != "jellyfin" || got.BaseURL != "http://jellyfin.invalid:8096" ||
		got.AddressPolicy != netpolicy.OperatorService || got.CredentialType != "" ||
		!bytes.Contains(got.Overrides, []byte("concurrency")) {
		t.Errorf("Upstream = %+v, %v", got, err)
	}
}

func TestUpstreams_UnknownID(t *testing.T) {
	_, err := store.NewUpstreams(testdb.New(t)).Upstream(t.Context(), 42)

	if !errors.Is(err, outbound.ErrNoUpstream) {
		t.Errorf("err = %v", err)
	}
}

func TestUpstreams_SetURLAndCredential(t *testing.T) {
	upstreams := store.NewUpstreams(testdb.New(t))
	id := createUpstream(t, upstreams)

	err := errors.Join(
		upstreams.SetURL(t.Context(), id, baseURL(t, "https://moved.invalid")),
		upstreams.SetCredential(t.Context(), id, "jellyfin_api_key", "k1", []byte{1}),
		upstreams.SetCredential(t.Context(), id, "jellyfin_api_key", "k2", []byte{2}), // replaces
	)
	got, readErr := upstreams.Upstream(t.Context(), id)

	if err != nil || readErr != nil || got.BaseURL != "https://moved.invalid" || got.KeyID != "k2" ||
		!bytes.Equal(got.Ciphertext, []byte{2}) || got.CredentialType != "jellyfin_api_key" {
		t.Errorf("Upstream = %+v, %v, %v", got, err, readErr)
	}
}

func TestState_RoundTrip(t *testing.T) {
	upstreams := store.NewUpstreams(testdb.New(t))
	id := createUpstream(t, upstreams)
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	want := upstream.State{
		Outcome: upstream.RateLimited, LastSuccess: at, LastFailure: at.Add(time.Second),
		HoldUntil: at.Add(time.Minute), HoldCause: upstream.RateLimited,
		Breaker:  upstream.Breaker{Failures: 2, OpenUntil: at.Add(time.Hour), Interval: time.Minute},
		QuotaDay: "2030-01-02", QuotaUsed: 3, CredentialMAC: []byte{1, 2},
	}

	empty, emptyErr := upstreams.LoadState(t.Context(), id)
	err := errors.Join(upstreams.SaveState(t.Context(), id, want), upstreams.SaveState(t.Context(), id, want))
	got, readErr := upstreams.LoadState(t.Context(), id)

	if emptyErr != nil || !reflect.DeepEqual(empty, upstream.State{}) {
		t.Errorf("state before any save = %+v, %v", empty, emptyErr)
	}
	if err != nil || readErr != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v (%v, %v)", got, want, err, readErr)
	}
}

func TestState_NeverWritesUpstreamRow(t *testing.T) {
	pool := testdb.New(t)
	upstreams := store.NewUpstreams(pool)
	id := createUpstream(t, upstreams)
	row := func() (version string) {
		// xmin changes on any update, even one that sets the same values.
		if err := pool.QueryRow(t.Context(), `select xmin::text from upstream where id = $1`, id).Scan(&version); err != nil {
			t.Fatal(err)
		}
		return version
	}
	before := row()

	err := upstreams.SaveState(t.Context(), id, upstream.State{Outcome: upstream.Unavailable})

	if err != nil || row() != before {
		t.Errorf("saving state touched the upstream row (%v)", err)
	}
}
