// Package images serves the artwork of Jellyfin items through a disk cache
// (docs/ARCHITECTURE.md 2.2, 2.8). It takes identifiers only: no URL, from a
// caller or from a response, is ever fetched.
package images

import (
	"context"
	"errors"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
)

// Ref names one picture.
type Ref struct {
	Server          int64
	Item, Kind, Tag string
	Width           int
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
	MaxAge  time.Duration // how long an unused picture is kept; 30 days when zero
	MaxSize int64         // bytes the cache may hold after a purge; 512 MiB when zero
}

// Service fetches and keeps pictures.
type Service struct{ cfg Config }

// New returns a service.
func New(cfg Config) *Service { return &Service{cfg: cfg} }

// Width is the width asked of the server for a requested one.
func Width(requested int) int { return 0 }

// Get returns the picture.
func (s *Service) Get(ctx context.Context, ref Ref) (Picture, error) {
	return Picture{}, ErrUnavailable
}

// Purge removes pictures not used for MaxAge, then the least recently used
// until the cache holds MaxSize or less. It reports how many it removed.
func (s *Service) Purge(ctx context.Context) (int, error) { return 0, nil }

// Clear removes every picture and reports how many.
func (s *Service) Clear(ctx context.Context) (int, error) { return 0, nil }
