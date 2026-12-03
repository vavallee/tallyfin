package auth

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// ErrUsername is returned for a name that cannot be a username.
var ErrUsername = errors.New("a username is 3 to 64 characters of a-z, 0-9, dot, underscore or hyphen")

var usernamePattern = regexp.MustCompile(`^[a-z0-9._-]{3,64}$`)

// NormalizeUsername returns the form a username is stored and looked up in.
// Compatibility characters such as full-width letters fold to their plain
// form first, so names that look alike are one name.
func NormalizeUsername(raw string) (string, error) {
	name := strings.ToLower(norm.NFKC.String(strings.TrimSpace(raw)))
	if !usernamePattern.MatchString(name) {
		return "", ErrUsername
	}
	return name, nil
}

// RedirectPath returns target if it is a path on this server, else "/" (C11).
// Browsers read a backslash as a slash and drop tabs and newlines, so either
// can turn a path into another host's address.
func RedirectPath(target string) string {
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") ||
		strings.ContainsRune(target, '\\') || strings.ContainsFunc(target, unicode.IsControl) {
		return "/"
	}
	if u, err := url.Parse(target); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return target
}
