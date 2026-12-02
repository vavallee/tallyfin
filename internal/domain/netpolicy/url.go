package netpolicy

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const maxURLLength = 2048

// ErrInvalidURL means a URL has a form that is not accepted. Its text never
// repeats the input, which may hold a credential.
var ErrInvalidURL = errors.New("invalid URL")

func invalid(reason string) error { return fmt.Errorf("%w: %s", ErrInvalidURL, reason) }

// URL is a base URL that ParseURL accepted. Only ParseURL can set it.
type URL struct{ s string }

// String returns the normalised URL, with no trailing slash.
func (u URL) String() string { return u.s }

// ParseURL is the one validator for every URL that is stored (B30): http or
// https, a host, an optional port and path prefix, and nothing else. A literal
// address is checked against p here; a name is checked each time it is
// connected to.
func ParseURL(raw string, p Policy) (URL, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxURLLength {
		return URL{}, invalid("too long")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return URL{}, invalid("cannot be parsed")
	}
	if err := CheckTarget(u, p); err != nil {
		return URL{}, err
	}
	if err := checkBase(raw, u); err != nil {
		return URL{}, err
	}
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	return URL{u.String()}, nil
}

// checkBase holds the rules for a base URL that a request URL need not meet.
func checkBase(raw string, u *url.URL) error {
	switch {
	case strings.ContainsAny(raw, "?#"):
		return invalid("must not have a query or fragment")
	case u.RawPath != "":
		return invalid("path has unusual escapes")
	}
	segments := strings.Split(u.Path, "/")
	if slices.Contains(segments, ".") || slices.Contains(segments, "..") {
		return invalid("path has dot segments")
	}
	return nil
}

// CheckTarget holds the rules every request and redirect target meets.
func CheckTarget(u *url.URL, p Policy) error {
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return invalid("scheme must be http or https")
	case u.User != nil:
		return invalid("must not contain user information")
	}
	if err := checkPort(u); err != nil {
		return err
	}
	return checkHost(u, p)
}

func checkPort(u *url.URL) error {
	if strings.HasSuffix(u.Host, ":") {
		return invalid("empty port")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return invalid("port must be 1 to 65535")
		}
	}
	return nil
}

func checkHost(u *url.URL, p Policy) error {
	host := u.Hostname()
	bracketed := strings.HasPrefix(u.Host, "[")
	addr, err := netip.ParseAddr(host)
	switch {
	case bracketed && (err != nil || !addr.Is6()):
		return invalid("brackets must hold an IPv6 address")
	case err == nil:
		return p.Check(addr)
	case host == "" || strings.ContainsFunc(host, notHostRune):
		return invalid("host is missing or has characters a name cannot have")
	case looksNumeric(host):
		// Resolvers read 127.1, 0x7f.0.0.1 and 2130706433 as addresses.
		return invalid("write an IPv4 address as four decimal numbers")
	}
	return nil
}

func notHostRune(r rune) bool {
	isLetter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
	return !isLetter && (r < '0' || r > '9') && r != '-' && r != '.' && r != '_'
}

// looksNumeric reports whether the last label is a number, which no host name's
// is.
func looksNumeric(host string) bool {
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	last := strings.ToLower(labels[len(labels)-1])
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		return strings.Trim(hex, "0123456789abcdef") == ""
	}
	return last == "" || strings.Trim(last, "0123456789") == ""
}
