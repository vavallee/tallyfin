package outbound

import (
	"context"
	"net/netip"
	"slices"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
)

// PlaintextToPublic reports whether calls to an upstream, and its credential
// with them, cross a public network unencrypted: its URL is http and its host
// is, or resolves to, a public address. A name that does not resolve is not
// reported.
func (m *Manager) PlaintextToPublic(ctx context.Context, id int64) (bool, error) {
	record, err := m.cfg.Registry.Upstream(ctx, id)
	if err != nil {
		return false, err
	}
	base, _, err := parseRecord(record)
	if err != nil || base.Scheme != "http" {
		return false, err
	}
	addresses := []netip.Addr{}
	if literal, err := netip.ParseAddr(base.Hostname()); err == nil {
		addresses = append(addresses, literal)
	} else {
		resolver := m.cfg.Resolver
		if resolver == nil {
			resolver = systemResolver
		}
		// A failed lookup leaves no address, so nothing to warn about.
		found, _ := resolver.LookupNetIP(ctx, "ip", base.Hostname())
		addresses = found
	}
	return slices.ContainsFunc(addresses, func(a netip.Addr) bool { return netpolicy.Public.Check(a) == nil }), nil
}
