package fixture

import (
	"fmt"
	"net"
	"net/netip"
	neturl "net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vavallee/tallyfin/internal/redact"
)

const (
	redacted     = "redacted"
	syntheticURL = "http://jellyfin.example.invalid:8096"
	noTime       = "0001-01-01T00:00:00Z"
	maxIDNumber  = 1_000_000_000_000
)

var users = []string{"alice", "bob", "carol", "dave", "erin", "frank"}

// ID is the synthetic identifier number n.
func ID(n uint64) string { return fmt.Sprintf("%032d", n%maxIDNumber) }

// UserName is the synthetic user name number n, from 0.
func UserName(n int) string {
	if n < len(users) {
		return users[n]
	}
	return fmt.Sprintf("%s-%d", users[n%len(users)], n/len(users)+1)
}

var (
	syntheticID   = regexp.MustCompile(`^0{20}\d{12}$`)
	syntheticUser = regexp.MustCompile(`^(?:` + strings.Join(users, "|") + `)(?:-\d+)?$`)
	syntheticName = regexp.MustCompile(`^synthetic(?: [a-z]+){1,2} \d+$`)
	syntheticPath = regexp.MustCompile(`^/media/synthetic-\d+(?:/synthetic-\d+(?:\.[a-z0-9]{2,4})?)*$`)
	versionText   = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]{0,31}$`)
	vocabulary    = regexp.MustCompile(`^[A-Za-z0-9 _.,;:+()\[\]/-]{0,64}$`)

	email = regexp.MustCompile(`[^\s@]+@[^\s@]+\.[A-Za-z]{2,}`)
	ipv4  = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
	ipv6  = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:.]*:[0-9A-Fa-f.]*`)
	guid  = regexp.MustCompile(`[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}`)
	word  = regexp.MustCompile(`[A-Za-z0-9]{16,}`)

	// The documentation ranges of RFC 5737 and RFC 3849.
	documentation = []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("2001:db8::/32"),
	}
)

func documented(addr netip.Addr) bool {
	return slices.ContainsFunc(documentation, func(p netip.Prefix) bool { return p.Contains(addr.Unmap()) })
}

// hostAddress reads "ip" or "ip:port".
func hostAddress(s string) (netip.Addr, bool) {
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	addr, err := netip.ParseAddr(strings.Trim(s, "[]"))
	return addr, err == nil
}

// foreignAddress reports an address in s outside the documentation ranges.
func foreignAddress(s string) bool {
	for _, candidate := range append(ipv4.FindAllString(s, -1), ipv6.FindAllString(s, -1)...) {
		if addr, err := netip.ParseAddr(candidate); err == nil && !documented(addr) {
			return true
		}
	}
	return false
}

// tokenShaped reports a run of text that could be a key or a real identifier.
func tokenShaped(s string) bool {
	if guid.MatchString(s) {
		return true
	}
	return slices.ContainsFunc(word.FindAllString(s, -1), func(w string) bool {
		return strings.ContainsAny(w, "0123456789") && strings.IndexFunc(w, isLetter) >= 0
	})
}

func isLetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

// secretText is what no free text may hold.
func secretText(s string) string {
	switch {
	case redact.String(s) != s:
		return "holds a credential"
	case email.MatchString(s):
		return "holds an e-mail address"
	case tokenShaped(s):
		return "holds something shaped like a token or a real identifier"
	}
	return ""
}

func freeText(s string) string {
	if foreignAddress(s) {
		return "holds an address outside the documentation ranges"
	}
	return secretText(s)
}

// problem says why s may not stand in a field of the kind, or "".
func problem(k kind, s string) string {
	if s == "" {
		return ""
	}
	if k == keep {
		return freeText(s)
	}
	if k == version { // four numbers are a version here, not an address
		return unless(versionText.MatchString(s) && secretText(s) == "", "is not a version")
	}
	return unless(synthetic(k, s), "is not a synthetic value of its kind")
}

func unless(ok bool, otherwise string) string {
	if ok {
		return ""
	}
	return otherwise
}

func synthetic(k kind, s string) bool {
	switch k {
	case user:
		return syntheticUser.MatchString(s)
	case name:
		return syntheticName.MatchString(s) || syntheticUser.MatchString(s)
	case id:
		return syntheticID.MatchString(s)
	case credential:
		return s == redacted
	case address:
		addr, ok := hostAddress(s)
		return ok && documented(addr)
	case subnet:
		return syntheticSubnet(s)
	case url:
		return syntheticHost(s)
	case path:
		return syntheticPath.MatchString(s)
	case when:
		_, err := time.Parse(time.RFC3339Nano, s)
		return err == nil && strings.HasSuffix(s, "Z")
	}
	return false
}

func syntheticSubnet(s string) bool {
	if prefix, err := netip.ParsePrefix(s); err == nil {
		return documented(prefix.Addr())
	}
	if addr, ok := hostAddress(s); ok {
		return documented(addr)
	}
	return strings.HasSuffix(s, ".invalid")
}

func syntheticHost(s string) bool {
	u, err := neturl.Parse(s)
	if err != nil || u.User != nil || u.RawQuery != "" {
		return false
	}
	if addr, parseErr := netip.ParseAddr(u.Hostname()); parseErr == nil {
		return documented(addr)
	}
	return strings.HasSuffix(u.Hostname(), ".invalid")
}
