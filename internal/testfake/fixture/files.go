package fixture

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Scan checks every file of a fixture tree: JSON documents, and README files
// as free text. Anything else is refused.
func Scan(tree fs.FS) ([]Finding, error) {
	var found []Finding
	err := fs.WalkDir(tree, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := fs.ReadFile(tree, file)
		if err != nil {
			return err
		}
		switch {
		case strings.HasSuffix(file, ".json"):
			found = append(found, ScanDocument(file, body)...)
		case entry.Name() != "README.md":
			found = append(found, Finding{File: file, Problem: "is not a fixture file"})
		case freeText(string(body)) != "":
			found = append(found, Finding{File: file, Problem: freeText(string(body))})
		}
		return nil
	})
	return found, err
}

// Recorder writes captured traffic into a directory, redacted. Nothing is held
// or written as it was captured.
type Recorder struct {
	dir      string
	redactor *Redactor
	files    map[string][]byte
	answers  map[string]int // by file stem
	messages []json.RawMessage
	dropped  map[string]bool
}

// NewRecorder returns a Recorder for dir.
func NewRecorder(dir string) *Recorder {
	return &Recorder{
		dir: dir, redactor: NewRedactor(),
		files: map[string][]byte{}, answers: map[string]int{}, dropped: map[string]bool{},
	}
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func (r *Recorder) clean(body []byte) ([]byte, error) {
	clean, dropped, err := r.redactor.Redact(body)
	for _, field := range dropped {
		r.dropped[field] = true
	}
	return clean, err
}

// Response adds the answer to one request. The route is the pattern, such as
// "GET /Items/{id}/Ancestors", never the path with its identifiers. A body that
// is not JSON, such as a startup page, is recorded only as being so.
func (r *Recorder) Response(route string, status int, body []byte) error {
	if !json.Valid(body) {
		body = []byte(`{"NotJSON": true}`)
	}
	clean, err := r.clean(body)
	if err != nil {
		return err
	}
	stem := fmt.Sprintf("%s.%d", strings.Trim(notSlug.ReplaceAllString(strings.ToLower(route), "-"), "-"), status)
	r.answers[stem]++
	if n := r.answers[stem]; n > 1 {
		stem = fmt.Sprintf("%s.%d", stem, n)
	}
	r.files[stem+".json"] = clean
	return nil
}

// Message adds one websocket message.
func (r *Recorder) Message(body []byte) error {
	clean, err := r.clean(body)
	if err != nil {
		return err
	}
	r.messages = append(r.messages, clean)
	return nil
}

// Close writes the files and returns the paths of every field dropped. It
// writes nothing if any of them would not pass the scanner.
func (r *Recorder) Close() ([]string, error) {
	if len(r.messages) > 0 {
		all, err := json.MarshalIndent(r.messages, "", "  ")
		if err != nil {
			return nil, err
		}
		r.files["websocket.json"] = all
	}
	names := slices.Sorted(maps.Keys(r.files))
	for _, name := range names {
		if found := ScanDocument(name, r.files[name]); len(found) > 0 {
			return nil, fmt.Errorf("not written: %s", found[0])
		}
	}
	if err := os.MkdirAll(r.dir, 0o750); err != nil {
		return nil, err
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(r.dir, name), append(r.files[name], '\n'), 0o600); err != nil {
			return nil, err
		}
	}
	return slices.Sorted(maps.Keys(r.dropped)), nil
}
