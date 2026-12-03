package inbound

import (
	"net/http"
	"net/netip"
	"slices"
)

// fromNetwork reports whether the request may use the route's network grant.
// The address alone is not enough:
//   - behind a proxy that is not trusted, or a trusted one that named no
//     client, the address is the proxy's, which would open the route to
//     everyone the proxy serves;
//   - a browser on a listed network can be led here under a foreign name (DNS
//     rebinding), so the Host must be an address or a name that was configured.
func (rt *Router) fromNetwork(route Route, r *http.Request) bool {
	client := ClientFrom(r.Context())
	if client.Relayed || client.ViaTrustedProxy && rt.trusted(client.Addr) {
		return false
	}
	listed := slices.ContainsFunc(route.Networks, func(p netip.Prefix) bool { return p.Contains(client.Addr) })
	if !listed {
		return false
	}
	forwarded := lastValue(r.Header, "X-Forwarded-Host")
	return rt.addressOrKnown(r.Host) && (forwarded == "" || rt.addressOrKnown(forwarded))
}

func (rt *Router) addressOrKnown(host string) bool {
	name := hostName(host)
	_, err := netip.ParseAddr(name)
	return err == nil || rt.hosts[name]
}
