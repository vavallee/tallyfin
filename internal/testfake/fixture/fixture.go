// Package fixture makes recorded Jellyfin documents safe to commit: an
// allowlist redactor, the scanner that checks what was committed, and the
// recorder that writes only what the redactor returned. The redactor and the
// scanner share one table of rules.
package fixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Redactor rewrites documents. The same real value becomes the same synthetic
// one for as long as the Redactor lives.
type Redactor struct {
	seen  map[string]string // kind and real value to replacement
	count map[kind]int
}

// NewRedactor returns a Redactor.
func NewRedactor() *Redactor { return &Redactor{seen: map[string]string{}, count: map[kind]int{}} }

// decode reads exactly one JSON value, keeping numbers as written.
func decode(document []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(document))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, errors.New("is not JSON")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("has more than one JSON value")
	}
	return value, nil
}

// Redact returns the document with only allowed fields and synthetic values,
// and the paths of the fields it dropped.
func (r *Redactor) Redact(document []byte) (clean []byte, dropped []string, err error) {
	value, err := decode(document)
	if err != nil {
		return nil, nil, fmt.Errorf("the document %w", err)
	}
	gone := map[string]bool{}
	clean, err = json.MarshalIndent(r.walk(value, keep, "", gone), "", "  ")
	return clean, slices.Sorted(maps.Keys(gone)), err
}

// walk rewrites a value standing in a field of kind k.
func (r *Redactor) walk(value any, k kind, at string, gone map[string]bool) any {
	switch typed := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for _, key := range slices.Sorted(maps.Keys(typed)) { // a stable order of replacements
			if rule, ok := allowed[key]; ok {
				out[key] = r.walk(typed[key], rule, join(at, key), gone)
			} else {
				gone[join(at, key)] = true
			}
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = r.walk(item, k, at, gone)
		}
		return out
	case string:
		return r.text(k, typed)
	}
	return value
}

func join(at, key string) string {
	if at == "" {
		return key
	}
	return at + "." + key
}

// text keeps the server's vocabulary and replaces everything else.
func (r *Redactor) text(k kind, s string) string {
	switch {
	case s == "":
		return s
	case k == credential:
		return redacted
	case k == keep:
		return keptAs(s, vocabulary.MatchString(s) && freeText(s) == "")
	case k == version:
		return keptAs(s, problem(version, s) == "")
	case k == when:
		parsed, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return noTime
		}
		return parsed.UTC().Format(time.RFC3339Nano)
	case k == url:
		return syntheticURL
	case k == subnet:
		if prefix, err := netip.ParsePrefix(s); err == nil {
			return documentationFor(prefix.Addr())
		}
		if _, ok := hostAddress(s); !ok {
			return "proxy.example.invalid"
		}
		k = address
	}
	key := fmt.Sprintf("%d %s", k, s)
	if replacement, ok := r.seen[key]; ok {
		return replacement
	}
	replacement := replace(k, s, r.count[k])
	r.count[k]++
	r.seen[key] = replacement
	return replacement
}

func keptAs(s string, ok bool) string {
	if ok {
		return s
	}
	return redacted
}

func documentationFor(addr netip.Addr) string {
	if addr.Unmap().Is4() {
		return documentation[0].String()
	}
	return documentation[3].String()
}

// replace makes the nth synthetic value of a kind.
func replace(k kind, original string, n int) string {
	switch k {
	case user:
		return UserName(n)
	case id:
		return ID(uint64(n) + 1) // #nosec G115 -- a count, never negative
	case path:
		return fmt.Sprintf("/media/synthetic-%d", n+1)
	case address:
		if addr, ok := hostAddress(original); ok && !addr.Unmap().Is4() {
			return fmt.Sprintf("2001:db8::%x", n+1)
		}
		block := documentation[n/254%3].Addr().As4()
		block[3] = byte(n%254 + 1) // #nosec G115 -- below 255
		return netip.AddrFrom4(block).String()
	}
	return fmt.Sprintf("synthetic name %d", n+1)
}

// Finding is something a fixture must not contain.
type Finding struct{ File, Path, Problem string }

// String is the finding as one line.
func (f Finding) String() string { return strings.TrimSpace(f.File+" "+f.Path) + ": " + f.Problem }

// ScanDocument reports what a document must not contain. It never includes the
// offending value, which may be the secret.
func ScanDocument(file string, document []byte) []Finding {
	value, err := decode(document)
	if err != nil {
		return []Finding{{File: file, Problem: err.Error()}}
	}
	var found []Finding
	check(value, keep, "", func(at, problem string) { found = append(found, Finding{file, at, problem}) })
	return found
}

func check(value any, k kind, at string, report func(at, problem string)) {
	switch typed := value.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			if rule, ok := allowed[key]; ok {
				check(typed[key], rule, join(at, key), report)
			} else {
				report(join(at, key), "is not a field on the allowlist")
			}
		}
	case []any:
		for _, item := range typed {
			check(item, k, at, report)
		}
	case string:
		if p := problem(k, typed); p != "" {
			report(at, p)
		}
	}
}
