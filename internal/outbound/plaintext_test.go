package outbound_test

import (
	"context"
	"net/netip"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
)

type names map[string][]netip.Addr

func (n names) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	return n[host], nil
}

func TestManager_PlaintextToPublic(t *testing.T) {
	resolver := names{
		"nas.lan":    {netip.MustParseAddr("192.168.1.5")},
		"public.org": {netip.MustParseAddr("8.8.8.8")},
		"split.org":  {netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("2606:4700::1111")},
	}
	for base, want := range map[string]bool{
		"http://nas.lan:8096": false, "http://public.org": true, "https://public.org": false,
		"http://split.org": true, "http://8.8.8.8:8096": true, "http://127.0.0.1": false,
		"http://[fd00::1]": false, "http://unknown.invalid": false,
	} {
		h := newHarness(t)
		h.store.records[1] = upstream.Record{ID: 1, Kind: "jellyfin", BaseURL: base, AddressPolicy: netpolicy.OperatorService}
		m, err := outbound.NewManager(outbound.ManagerConfig{
			Registry: h.store, States: h.store, Secrets: h.ring, MACs: h.macs, Resolver: resolver,
		})
		if err != nil {
			t.Fatal(err)
		}

		got, err := m.PlaintextToPublic(t.Context(), 1)

		if err != nil || got != want {
			t.Errorf("%s: %v %v, want %v", base, got, err, want)
		}
	}
}
