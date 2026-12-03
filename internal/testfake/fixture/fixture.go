// Package fixture makes recorded Jellyfin documents safe to commit: an
// allowlist redactor, the scanner that checks what was committed, and the
// recorder that writes only what the redactor returned.
package fixture

import "io/fs"

// ID is the synthetic identifier number n.
func ID(n uint64) string { return "" }

// UserName is the synthetic user name number n, from 0.
func UserName(n int) string { return "" }

// Redactor rewrites documents. The same real value becomes the same synthetic
// one for as long as the Redactor lives.
type Redactor struct{}

// NewRedactor returns a Redactor.
func NewRedactor() *Redactor { return &Redactor{} }

// Redact returns the document with only allowed fields and synthetic values,
// and the paths of the fields it dropped.
func (r *Redactor) Redact(document []byte) (clean []byte, dropped []string, err error) {
	return nil, nil, nil
}

// Finding is something a fixture must not contain.
type Finding struct{ File, Path, Problem string }

// String is the finding as one line.
func (f Finding) String() string { return f.File + " " + f.Path + ": " + f.Problem }

// ScanDocument reports what a document must not contain. It never includes the
// offending value, which may be the secret.
func ScanDocument(name string, document []byte) []Finding { return nil }

// Scan checks every file of a fixture tree.
func Scan(tree fs.FS) ([]Finding, error) { return nil, nil }

// Recorder writes captured traffic into a directory, redacted.
type Recorder struct{}

// NewRecorder returns a Recorder for dir.
func NewRecorder(dir string) *Recorder { return &Recorder{} }

// Response adds the answer to one request. The route is the pattern, such as
// "GET /Items/{id}/Ancestors", never the path with its identifiers.
func (r *Recorder) Response(route string, status int, body []byte) error { return nil }

// Message adds one websocket message.
func (r *Recorder) Message(body []byte) error { return nil }

// Close writes the files and returns the paths of every field dropped.
func (r *Recorder) Close() ([]string, error) { return nil, nil }
