package inbound

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// forwardedHeaders are believed only from a trusted proxy, and removed
// otherwise so no later code can read them by mistake (B14).
var forwardedHeaders = []string{
	"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip",
	"Remote-User", "Remote-Groups",
}

// Client is who sent a request. The address and the fact that a trusted proxy
// vouched for it are separate: neither can be derived from the other.
type Client struct {
	Addr            netip.Addr
	ViaTrustedProxy bool
	Proto           string // http or https, as the client used it
	// Relayed means a peer that is not trusted said it forwarded the request,
	// so Addr is that peer and not necessarily whoever sent it.
	Relayed bool
}

// ClientFrom returns the client of the request ctx belongs to.
func ClientFrom(ctx context.Context) Client {
	client, _ := ctx.Value(clientKey).(Client)
	return client
}

func (rt *Router) forwarded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client := rt.client(r)
		if !client.ViaTrustedProxy {
			r = r.Clone(r.Context())
			for _, name := range forwardedHeaders {
				r.Header.Del(name)
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientKey, client)))
	})
}

func (rt *Router) client(r *http.Request) Client {
	client := Client{Proto: "http"}
	if r.TLS != nil {
		client.Proto = "https"
	}
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		client.Addr = peer.Addr().Unmap()
	}
	if !rt.trusted(client.Addr) {
		client.Relayed = slices.ContainsFunc([]string{"Forwarded", "X-Forwarded-For", "X-Real-Ip"},
			func(name string) bool { return len(r.Header.Values(name)) > 0 })
		return client
	}
	client.ViaTrustedProxy = true
	if proto := lastValue(r.Header, "X-Forwarded-Proto"); proto == "http" || proto == "https" {
		client.Proto = proto
	}
	client.Addr = rt.forwardedFor(r.Header, client.Addr)
	return client
}

func (rt *Router) trusted(addr netip.Addr) bool {
	return slices.ContainsFunc(rt.cfg.TrustedProxies, func(p netip.Prefix) bool { return p.Contains(addr) })
}

// forwardedFor reads X-Forwarded-For from the right, where our own proxies
// write, past any that are trusted themselves. Anything further left was
// supplied by the client.
func (rt *Router) forwardedFor(header http.Header, peer netip.Addr) netip.Addr {
	found := peer
	entries := strings.Split(strings.Join(header.Values("X-Forwarded-For"), ","), ",")
	for _, entry := range slices.Backward(entries) {
		addr, err := netip.ParseAddr(strings.TrimSpace(entry))
		if err != nil {
			return found
		}
		found = addr.Unmap()
		if !rt.trusted(found) {
			return found
		}
	}
	return found
}

// lastValue is the entry the nearest proxy added to a list header.
func lastValue(header http.Header, name string) string {
	all := strings.Join(header.Values(name), ",")
	return strings.TrimSpace(all[strings.LastIndex(all, ",")+1:])
}
