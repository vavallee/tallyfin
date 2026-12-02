// Package netpolicy decides which addresses and URLs outbound requests may use
// (docs/ARCHITECTURE.md 2.2). It does no I/O: internal/outbound applies it to
// every connection, and internal/store accepts only URLs it has built.
package netpolicy

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
)

// Policy names who a destination was typed by, and so what it may reach.
type Policy string

const (
	// OperatorService is for infrastructure the administrator runs: public,
	// private, carrier-grade NAT, loopback and unique-local addresses.
	OperatorService Policy = "operator-service"
	// Public is public unicast only.
	Public Policy = "public"
)

// ErrAddressRefused means the policy does not allow a destination.
var ErrAddressRefused = errors.New("destination address is not allowed")

func prefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(cidrs))
	for i, cidr := range cidrs {
		out[i] = netip.MustParsePrefix(cidr)
	}
	return out
}

// alwaysRefused applies under every policy. Cloud metadata services are listed
// first because several sit inside ranges that are otherwise private.
var alwaysRefused = prefixes(
	"100.100.100.200/32", "168.63.129.16/32", "fd00:ec2::254/128", "fd20:ce::254/128",
	"169.254.0.0/16", "fe80::/10", "fec0::/10", // link-local, site-local
	"0.0.0.0/8", "224.0.0.0/4", "ff00::/8", // this network, multicast
	"240.0.0.0/4", "192.0.0.0/24", "192.88.99.0/24", "198.18.0.0/15", "100::/64", "5f00::/16", // reserved
	"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "3fff::/20", // documentation
	"64:ff9b::/96", "64:ff9b:1::/48", // NAT64
	"2002::/16", // 6to4
	"2001::/23", // Teredo, benchmarking and other protocol assignments
)

var private = prefixes(
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10",
	"127.0.0.0/8", "::1/128", "fc00::/7",
)

var (
	// ipv4Compatible is the deprecated ::a.b.c.d form; ::1 is inside it.
	ipv4Compatible = netip.MustParsePrefix("::/96")
	globalUnicast6 = netip.MustParsePrefix("2000::/3")
)

func within(addr netip.Addr, set []netip.Prefix) bool {
	return slices.ContainsFunc(set, func(p netip.Prefix) bool { return p.Contains(addr) })
}

// Check reports why p refuses addr, or nil. An IPv4-mapped IPv6 address is
// judged as the IPv4 address it connects to.
func (p Policy) Check(addr netip.Addr) error {
	if !p.allows(addr) {
		return fmt.Errorf("%w: %s under the %q policy", ErrAddressRefused, addr, string(p))
	}
	return nil
}

func (p Policy) allows(addr netip.Addr) bool {
	if !p.known() || !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	switch {
	case within(addr, alwaysRefused), ipv4Compatible.Contains(addr) && addr != netip.IPv6Loopback():
		return false
	case within(addr, private):
		return p == OperatorService
	}
	return addr.Is4() || globalUnicast6.Contains(addr)
}

func (p Policy) known() bool { return p == OperatorService || p == Public }
