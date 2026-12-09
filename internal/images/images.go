// Package images serves the artwork of Jellyfin items through a disk cache
// (docs/ARCHITECTURE.md 2.2, 2.8). It takes identifiers only: no URL, from a
// caller or from a response, is ever fetched.
package images

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
)

const (
	// taggedFresh is how long a picture named with a tag is served without
	// asking again: the tag changes when the picture does. untaggedFresh is
	// for one named without.
	taggedFresh   = 24 * time.Hour
	untaggedFresh = 5 * time.Minute

	defaultMaxAge  = 30 * 24 * time.Hour
	defaultMaxSize = 512 << 20
	defaultWidth   = 600

	partPrefix = "part-" // a file still being written
)

// widths are the widths asked of a server: a short list, so a caller cannot
// fill the cache with one picture at every width.
var widths = []int{100, 200, 300, 400, 600, 800, 1200, 1920}

// pictureTypes are what is served. SVG is not one: it can carry script and is
// sent from Tallyfin's own origin.
var pictureTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// Ref names one picture.
type Ref struct {
	Server          int64
	Item, Kind, Tag string
	Width           int
}

// name is the entry's file name, which owes nothing to the words in ref.
func (r Ref) name() string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00%s\x00%s\x00%d", r.Server, r.Item, r.Kind, r.Tag, r.Width))
	return hex.EncodeToString(sum[:])
}

func (r Ref) fresh() time.Duration {
	if r.Tag == "" {
		return untaggedFresh
	}
	return taggedFresh
}

// Source asks a server for a picture.
type Source interface {
	Image(ctx context.Context, server int64, item, kind, tag string, width int, since string) (jellyfin.Image, error)
}

// Why there is no picture.
var (
	ErrNotFound    = errors.New("there is no such picture")
	ErrUnavailable = errors.New("the server could not be asked for the picture")
	ErrNotImage    = errors.New("what the server sent is not a picture")
)

// Picture is a picture ready to send.
type Picture struct {
	ContentType, ETag string
	Body              []byte
}

// Config is what the service needs.
type Config struct {
	Dir     string // the directory the cache owns
	Source  Source
	Enabled func(context.Context) bool // whether to keep pictures; always when nil
	Now     func() time.Time
	Logger  *slog.Logger
	MaxAge  time.Duration // how long an unused picture is kept; 30 days when zero
	MaxSize int64         // bytes the cache may hold after a purge; 512 MiB when zero
}

// Service fetches and keeps pictures. A file's modification time is when it
// was last used.
type Service struct{ cfg Config }

// New returns a service.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	cfg.MaxAge, cfg.MaxSize = cmp.Or(cfg.MaxAge, defaultMaxAge), cmp.Or(cfg.MaxSize, int64(defaultMaxSize))
	return &Service{cfg: cfg}
}

// Width is the width asked of the server for a requested one.
func Width(requested int) int {
	if requested <= 0 {
		return defaultWidth
	}
	for _, w := range widths {
		if requested <= w {
			return w
		}
	}
	return widths[len(widths)-1]
}

// entry is what is stored about a picture, as the first line of its file.
type entry struct {
	ContentType  string    `json:"contentType"`
	LastModified string    `json:"lastModified"`
	Checked      time.Time `json:"checked"`
	body         []byte
}

func (e entry) picture() Picture {
	sum := sha256.Sum256(e.body)
	return Picture{ContentType: e.ContentType, ETag: `"` + hex.EncodeToString(sum[:16]) + `"`, Body: e.body}
}

// Get returns the picture: the held one while it is fresh, and after that the
// one the server confirms or replaces. A server that cannot be asked leaves
// the held one in use.
func (s *Service) Get(ctx context.Context, ref Ref) (Picture, error) {
	keep := s.cfg.Enabled == nil || s.cfg.Enabled(ctx)
	path := filepath.Join(s.cfg.Dir, ref.name())
	held, have := entry{}, false
	if keep {
		held, have = read(path)
	}
	if have && s.cfg.Now().Sub(held.Checked) < ref.fresh() {
		s.used(path)
		return held.picture(), nil
	}
	got, err := s.cfg.Source.Image(ctx, ref.Server, ref.Item, ref.Kind, ref.Tag, ref.Width, held.LastModified)
	switch {
	case errors.Is(err, ErrNotFound):
		_ = os.Remove(path)
		return Picture{}, err
	case err != nil && have:
		s.used(path)
		return held.picture(), nil
	case err != nil:
		return Picture{}, err
	case !got.NotModified || !have:
		kind := http.DetectContentType(got.Body)
		if !slices.Contains(pictureTypes, kind) {
			return Picture{}, ErrNotImage
		}
		held = entry{ContentType: kind, LastModified: got.LastModified, body: got.Body}
	}
	held.Checked = s.cfg.Now()
	if keep {
		if err := s.write(path, held); err != nil {
			s.cfg.Logger.Warn("a picture could not be cached", "error", err)
		}
	}
	return held.picture(), nil
}

// read returns the entry in the file, and false when there is none that can be
// read.
func read(path string) (entry, bool) {
	// #nosec G304 -- the name is a hash under the cache's own directory.
	raw, err := os.ReadFile(path)
	if err != nil {
		return entry{}, false
	}
	line, body, found := bytes.Cut(raw, []byte{'\n'})
	var e entry
	if !found || json.Unmarshal(line, &e) != nil || len(body) == 0 {
		return entry{}, false
	}
	e.body = body
	return e, true
}

// write replaces the file in one step, so a reader never sees part of one.
func (s *Service) write(path string, e entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.cfg.Dir, 0o750); err != nil {
		return err
	}
	part, err := os.CreateTemp(s.cfg.Dir, partPrefix+"*")
	if err != nil {
		return err
	}
	_, err = part.Write(append(append(line, '\n'), e.body...))
	if err = errors.Join(err, part.Close()); err == nil {
		err = os.Rename(part.Name(), path)
	}
	if err != nil {
		_ = os.Remove(part.Name())
		return err
	}
	s.used(path)
	return nil
}

func (s *Service) used(path string) {
	now := s.cfg.Now()
	_ = os.Chtimes(path, now, now) // a file just removed needs no time
}

// held lists the files of the cache, least recently used first.
func (s *Service) held() ([]fs.FileInfo, error) {
	entries, err := os.ReadDir(s.cfg.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	files := make([]fs.FileInfo, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && info.Mode().IsRegular() {
			files = append(files, info)
		}
	}
	slices.SortFunc(files, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	return files, nil
}

// remove deletes a file and reports 1 if it was there to delete.
func (s *Service) remove(name string) (int, error) {
	err := os.Remove(filepath.Join(s.cfg.Dir, name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, nil
	case err != nil:
		return 0, err
	}
	return 1, nil
}

// Purge removes pictures not used for MaxAge, then the least recently used
// until the cache holds MaxSize or less. It reports how many it removed.
func (s *Service) Purge(ctx context.Context) (int, error) {
	files, err := s.held()
	if err != nil {
		return 0, err
	}
	var size int64
	for _, f := range files {
		size += f.Size()
	}
	var removed int
	cutoff := s.cfg.Now().Add(-s.cfg.MaxAge)
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		if !f.ModTime().Before(cutoff) && size <= s.cfg.MaxSize {
			break
		}
		n, err := s.remove(f.Name())
		if err != nil {
			return removed, err
		}
		removed, size = removed+n, size-f.Size()
	}
	return removed, nil
}

// Clear removes every picture and reports how many.
func (s *Service) Clear(ctx context.Context) (int, error) {
	files, err := s.held()
	if err != nil {
		return 0, err
	}
	var removed int
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		n, err := s.remove(f.Name())
		if err != nil {
			return removed, err
		}
		removed += n
	}
	return removed, nil
}
