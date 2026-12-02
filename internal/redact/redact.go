// Package redact keeps credentials out of logs and stored error text (C2). It
// replaces only the secret, so the rest of a message stays readable.
package redact

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

const (
	placeholder = "[REDACTED]"
	// maxScanBytes bounds the work one value can cause. A longer one is
	// replaced whole rather than passed through unscanned.
	maxScanBytes = 1 << 20
)

// names is the one list of secret names, in lower case. Each is matched as a
// query or form parameter, a header and a JSON key, without regard to case.
var names = []string{
	"api_key", "api-key", "apikey", "x-api-key",
	"token", "access_token", "access-token", "accesstoken", "refresh_token", "refreshtoken",
	"x-emby-token", "x-mediabrowser-token", "x-emby-authorization", "x-gotify-key",
	"password", "passwd", "pw",
	"secret", "client_secret", "clientsecret",
	"authorization", "proxy-authorization", "cookie", "set-cookie",
}

// Names returns the secret names.
func Names() []string { return slices.Clone(names) }

// nameGroup matches any name, longest first so that none is cut short.
var nameGroup = func() string {
	quoted := Names()
	slices.SortFunc(quoted, func(a, b string) int { return len(b) - len(a) })
	for i, name := range quoted {
		quoted[i] = regexp.QuoteMeta(name)
	}
	return "(?:" + strings.Join(quoted, "|") + ")"
}()

type rule struct {
	pattern     *regexp.Regexp
	replacement string
}

// keep builds a rule whose first group stays and the rest of the match goes.
func keep(pattern string) rule {
	return rule{regexp.MustCompile(pattern), "${1}" + placeholder}
}

// key matches a secret name, also with a prefix: smtp_password, CurrentPassword.
var key = `[a-z0-9_-]*` + nameGroup

// rules apply in order. A match that ends early would leave part of a secret
// behind, so each one runs to the widest plausible end.
var rules = []rule{
	// JSON: "name": "value" and "name": ["value", ...].
	keep(`(?i)("` + key + `"\s*:\s*\[)[^\]]*`),
	keep(`(?i)("` + key + `"\s*:\s*")(?:\\.|[^"\\])*`),
	// The same JSON quoted inside another string.
	keep(`(?i)(\\"` + key + `\\"\s*:\s*\\")[^\\]*`),
	// Quoted assignment, as in Authorization: MediaBrowser Token="...".
	keep(`(?i)(\b` + key + `\s*=\s*")[^"]*`),
	keep(`(?i)(\b` + key + `\s*=\s*')[^']*`),
	// Query, form and connection-string assignment.
	keep(`(?i)(\b` + key + `\s*=\s*)[^&#\s"'<>]+`),
	// Header, to the end of the line.
	keep(`(?i)(\b` + key + `\s*:\s*)[^\r\n]+`),
	// URL user information, with or without a password.
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^/@\s:"]+:)[^/@\s"]*@`), "${1}" + placeholder + "@"},
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/@\s:"\[\]]+@`), "${1}" + placeholder + "@"},
	// Webhook URLs that carry the secret in the path.
	keep(`(?i)(discord(?:app)?\.com/api(?:/v\d+)?/webhooks/)[^\s"'?#]*[^\s"'?#:]`),
	keep(`(?i)(hooks\.slack(?:-gov)?\.com/(?:services|workflows|triggers)/)[^\s"'?#]*[^\s"'?#:]`),
	keep(`(?i)(/bot)\d+(?::|%3a)[a-z0-9_-]+`),
	// Tallyfin's own API tokens, wherever they appear.
	keep(`(tfy_)[A-Za-z0-9]+_[A-Za-z0-9_-]+`),
}

// String returns s with every recognised secret replaced.
func String(s string) string {
	if len(s) > maxScanBytes {
		return placeholder
	}
	for _, r := range rules {
		s = r.pattern.ReplaceAllString(s, r.replacement)
	}
	return s
}

// redactedError answers errors.Is from its cause but does not unwrap to it, so
// errors.As cannot reach the unredacted text.
type redactedError struct {
	message string
	cause   error
}

func (e redactedError) Error() string { return e.message }

func (e redactedError) Is(target error) bool { return errors.Is(e.cause, target) }

// Error returns an error with redacted text that errors.Is still matches. Use it
// where an outbound call returns: Go's *url.Error carries the full URL.
func Error(err error) error {
	if err == nil {
		return nil
	}
	// A *url.Error is copied, so errors.As on it reads a redacted URL.
	if urlErr, ok := err.(*url.Error); ok { //nolint:errorlint // only the outermost error can be rebuilt
		return &url.Error{Op: urlErr.Op, URL: String(urlErr.URL), Err: Error(urlErr.Err)}
	}
	return redactedError{message: String(err.Error()), cause: err}
}
