package config

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const httpAddrName = "TALLYFIN_HTTP_ADDR"

var hostNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_.-]*[A-Za-z0-9_.])?$`)

func (l *loader) httpAddr() string {
	addr := l.plain(httpAddrName, defaultHTTPAddr)
	_, port, err := net.SplitHostPort(addr)
	if _, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil {
		l.fail("%s must be host:port or :port", httpAddrName)
	}
	return addr
}

// HTTPAddr reads only the listen address.
func HTTPAddr(lookup LookupFunc) (string, error) {
	l := &loader{lookup: lookup}
	addr := l.httpAddr()
	return addr, errors.Join(l.errs...)
}

// list reads a comma-separated variable.
func (l *loader) list(name string) []string {
	var entries []string
	for entry := range strings.SplitSeq(l.value(name), ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// networks reads addresses and CIDR prefixes. A prefix of length zero is
// refused: whatever the list grants, it would grant to everyone.
func (l *loader) networks(name string) []netip.Prefix {
	var prefixes []netip.Prefix
	for _, entry := range l.list(name) {
		prefix, err := netip.ParsePrefix(entry)
		if addr, addrErr := netip.ParseAddr(entry); addrErr == nil {
			prefix, err = netip.PrefixFrom(addr, addr.BitLen()), nil
		}
		if err != nil || prefix.Bits() == 0 {
			l.fail("%s entry %q must be an address or a CIDR narrower than everything", name, entry)
			continue
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes
}

// hostList reads host names and addresses, without scheme or port.
func (l *loader) hostList(name string) []string {
	hosts := l.list(name)
	for _, host := range hosts {
		if _, err := netip.ParseAddr(host); err != nil && !hostNamePattern.MatchString(host) {
			l.fail("%s entry %q must be a host name or address, without scheme or port", name, host)
		}
	}
	return hosts
}

func (l *loader) boolean(name string, fallback bool) bool {
	raw := l.value(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		l.fail("%s must be true or false", name)
	}
	return value
}

// maxDays keeps a duration of days far from overflowing.
const maxDays = 36500

// days reads a whole number of days, at least min.
func (l *loader) days(name string, fallback, min int) int {
	raw := l.value(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min || value > maxDays {
		l.fail("%s must be a number of days from %d to %d", name, min, maxDays)
		return fallback
	}
	return value
}

// logLevels are the names a log level may be given by.
var logLevels = map[string]slog.Level{
	"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
}

func (l *loader) logLevel(name string) slog.Level {
	level, known := logLevels[strings.ToLower(l.plain(name, "info"))]
	if !known {
		l.fail("%s must be debug, info, warn or error", name)
	}
	return level
}

// Hosts are the names the service answers to while it asks for no credential:
// the public URL's, the loopback names, and the configured ones.
func (c Config) Hosts() []string {
	var hosts []string
	if public, err := url.Parse(c.PublicURL); err == nil {
		hosts = append(hosts, public.Hostname())
	}
	for _, host := range append([]string{"localhost", "127.0.0.1", "::1"}, c.AllowedHosts...) {
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	return hosts
}
