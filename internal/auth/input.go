package auth

import "errors"

// ErrUsername is returned for a name that cannot be a username.
var ErrUsername = errors.New("a username is 3 to 64 characters of a-z, 0-9, dot, underscore or hyphen")

// NormalizeUsername returns the form a username is stored and looked up in.
func NormalizeUsername(string) (string, error) { return "", nil }

// RedirectPath returns target if it is a path on this server, else "/".
func RedirectPath(string) string { return "" }
