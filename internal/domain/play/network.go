package play

import (
	"net/netip"
	"slices"
	"strings"
)

// Network is where a viewer is, relative to the server.
type Network string

// The classes of network.
const (
	LAN            Network = "lan"
	WAN            Network = "wan"
	UnknownNetwork Network = "unknown"
)

// fallbackSubnets are what Jellyfin 10.11 calls local when it has no list of
// its own (NetworkManager.InitializeLan). Loopback is always local.
var fallbackSubnets = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fec0::/10"),
}

// address reads a viewer's address, with or without a port.
func address(s string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone(""), true
	}
	withPort, err := netip.ParseAddrPort(s)
	return withPort.Addr().Unmap().WithZone(""), err == nil
}

// prefix reads a subnet or a single address.
func prefix(s string) (netip.Prefix, bool) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), true
	}
	a, err := netip.ParseAddr(s)
	return netip.PrefixFrom(a, a.BitLen()), err == nil
}

// lanSubnets splits a server's list into what is local and, marked "!", what is
// not.
func lanSubnets(listed []string) (local, excluded []netip.Prefix) {
	for _, entry := range listed {
		entry, not := strings.CutPrefix(strings.TrimSpace(entry), "!")
		p, ok := prefix(entry)
		switch {
		case !ok:
		case not:
			excluded = append(excluded, p)
		default:
			local = append(local, p)
		}
	}
	if len(local) == 0 {
		local = fallbackSubnets
	}
	return local, excluded
}

// Classify says whether a viewer's address is local by the server's subnets.
func Classify(viewer string, subnets []string) Network {
	a, ok := address(viewer)
	if !ok {
		return UnknownNetwork
	}
	local, excluded := lanSubnets(subnets)
	contains := func(p netip.Prefix) bool { return p.Contains(a) }
	if a.IsLoopback() || slices.ContainsFunc(local, contains) && !slices.ContainsFunc(excluded, contains) {
		return LAN
	}
	return WAN
}

// sharedAddressUsers is how many users at once make one private address look
// like a proxy rather than a viewer's device.
const sharedAddressUsers = 3

// shared are the private addresses that too many users are playing from.
func shared(sessions []Session) []string {
	users := map[string]map[string]bool{}
	for _, s := range sessions {
		a, ok := address(s.RemoteAddress)
		if !ok || s.Item == nil || !a.IsPrivate() && !a.IsLoopback() {
			continue
		}
		if users[a.String()] == nil {
			users[a.String()] = map[string]bool{}
		}
		users[a.String()][s.UserID] = true
	}
	var out []string
	for a, who := range users {
		if len(who) >= sharedAddressUsers {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return out
}

// locate notes where p is being watched from. An address once shown to be
// shared stays unclassified for the play.
func (a *application) locate(p *Instance, s Session) {
	known, ok := address(s.RemoteAddress)
	viewer := ""
	if ok {
		viewer = known.String()
	}
	switch {
	case ok && slices.Contains(a.state.SharedAddresses, viewer):
		p.Network = UnknownNetwork
	case viewer != p.RemoteAddress || p.Network == "":
		p.Network = Classify(viewer, a.settings.LocalSubnets)
	}
	p.RemoteAddress = viewer
}
