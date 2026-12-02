package netpolicy_test

import (
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
)

func TestParseURL_NormalisesAcceptedURLs(t *testing.T) {
	for raw, want := range map[string]string{
		"http://jellyfin:8096":           "http://jellyfin:8096",
		" https://Media.Example.org/ ":   "https://media.example.org",
		"HTTPS://example.org/jellyfin//": "https://example.org/jellyfin",
		"http://192.168.1.10:8096/base":  "http://192.168.1.10:8096/base",
		"http://[fd12::1]:8096":          "http://[fd12::1]:8096",
	} {
		got, err := netpolicy.ParseURL(raw, netpolicy.OperatorService)
		if err != nil || got.String() != want {
			t.Errorf("ParseURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
}

func TestParseURL_Refuses(t *testing.T) {
	for name, raw := range map[string]string{ //nolint:gosec // G101: a made-up credential is one of the refused cases
		"empty":                "",
		"no scheme":            "jellyfin:8096",
		"relative":             "/path",
		"other scheme":         "file:///etc/passwd",
		"gopher":               "gopher://example.org",
		"user information":     "http://user:pw@example.org",
		"user without pw":      "http://user@example.org",
		"query":                "http://example.org/?a=1",
		"bare question mark":   "http://example.org/?",
		"fragment":             "http://example.org/#x",
		"no host":              "http://",
		"port only":            "http://:8096",
		"port zero":            "http://example.org:0",
		"port too large":       "http://example.org:65536",
		"control character":    "http://example.org/\r\nX: y",
		"space in host":        "http://exa mple.org",
		"too long":             "http://example.org/" + strings.Repeat("a", 2048),
		"metadata literal":     "http://169.254.169.254/latest",
		"mapped metadata":      "http://[::ffff:169.254.169.254]/",
		"zone id":              "http://[fe80::1%25eth0]/",
		"decimal IPv4":         "http://2130706433/",
		"hex IPv4":             "http://0x7f.0.0.1/",
		"short IPv4":           "http://127.1/",
		"octal IPv4":           "http://0177.0.0.1/",
		"trailing dot literal": "http://169.254.169.254./",
		"non-ASCII host":       "http://exаmple.org/",
		"dot-dot path":         "http://example.org/a/../b",
	} {
		if got, err := netpolicy.ParseURL(raw, netpolicy.OperatorService); err == nil {
			t.Errorf("%s: ParseURL(%q) accepted as %q", name, raw, got)
		}
	}
}

func TestParseURL_PublicPolicyRefusesPrivateLiterals(t *testing.T) {
	if _, err := netpolicy.ParseURL("http://192.168.1.10/", netpolicy.Public); err == nil {
		t.Error("public policy accepted a private literal")
	}
}

func TestParseURL_ErrorDoesNotEchoCredentials(t *testing.T) {
	_, err := netpolicy.ParseURL("http://user:c4n4ry@exa mple.org", netpolicy.Public)

	if err == nil || strings.Contains(err.Error(), "c4n4ry") {
		t.Errorf("err = %v", err)
	}
}

func FuzzValidateURL(f *testing.F) {
	for _, seed := range []string{"http://example.org", "https://[::1]:8096/x", "http://127.1", "http://user@h", "//h", "http://[::ffff:a9fe:a9fe]"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got, err := netpolicy.ParseURL(raw, netpolicy.Public)
		if err != nil {
			return
		}
		u, err := url.Parse(got.String())
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			t.Fatalf("accepted %q as %q (%v)", raw, got, err)
		}
		if addr, err := netip.ParseAddr(u.Hostname()); err == nil && netpolicy.Public.Check(addr) != nil {
			t.Fatalf("accepted a refused literal: %q", got)
		}
		again, err := netpolicy.ParseURL(got.String(), netpolicy.Public)
		if err != nil || again != got {
			t.Fatalf("not stable: %q -> %q -> %q (%v)", raw, got, again, err)
		}
	})
}
