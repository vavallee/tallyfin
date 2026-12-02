package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// loader reads variables and collects every validation error.
type loader struct {
	lookup LookupFunc
	errs   []error
}

func (l *loader) value(name string) string {
	v, _ := l.lookup(name)
	return strings.TrimSpace(v)
}

func (l *loader) plain(name, fallback string) string {
	if v := l.value(name); v != "" {
		return v
	}
	return fallback
}

// secret returns the value of NAME or the contents of the file NAME_FILE
// names, without surrounding whitespace (a file written by echo ends in a
// newline). It returns nil, and records why, when the secret is missing, both
// forms are set, or the file cannot be read.
func (l *loader) secret(name string) []byte {
	fileName := name + "_FILE"
	direct, path := l.value(name), l.value(fileName)
	if direct != "" && path != "" {
		l.fail("%s and %s are both set; set one", name, fileName)
		return nil
	}
	raw := []byte(direct)
	if path != "" {
		// #nosec G304 -- the operator chooses where the secret is mounted; the
		// path comes from the deployment's own environment, not from a request.
		body, err := os.ReadFile(path)
		if err != nil {
			l.fail("%s could not be read: %w", fileName, err)
			return nil
		}
		raw = body
	}
	if raw = bytes.TrimSpace(raw); len(raw) == 0 {
		l.fail("%s is required", name)
		return nil
	}
	return raw
}

// writableDir returns the directory NAME names, creating it if missing, and
// records an error unless it is absolute and a file can be created in it.
func (l *loader) writableDir(name, fallback string) string {
	dir := l.plain(name, fallback)
	if !filepath.IsAbs(dir) {
		l.fail("%s must be an absolute path", name)
		return dir
	}
	if err := probeWritable(dir); err != nil {
		l.fail("%s is not writable: %w", name, err)
	}
	return dir
}

func probeWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	probe, err := os.CreateTemp(dir, ".tallyfin-write-check-*")
	if err != nil {
		return err
	}
	return errors.Join(probe.Close(), os.Remove(probe.Name()))
}
