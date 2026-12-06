package ingest

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/servers"
)

// Config is what the service needs.
type Config struct {
	Servers  Servers
	Store    Store
	Excluder Excluder
	// Connect makes the connection to a server.
	Connect func(servers.Server) Connection
	// InstallID is this install's device id, whose session is not a viewer.
	InstallID string
	// KeepAddresses stores the addresses of viewers.
	KeepAddresses bool
	Logger        *slog.Logger
	// Reconcile is how often sessions are polled; never under 30 s.
	Reconcile time.Duration
	// Supervise is how often the list of servers is read.
	Supervise time.Duration
	// NewID names a play; a random UUID when nil.
	NewID func() string
}

// Service runs one worker per server.
type Service struct{ cfg Config }

// New returns a service.
func New(cfg Config) *Service { return &Service{cfg: cfg} }

// Run works until ctx ends, leaving open plays open.
func (s *Service) Run(ctx context.Context) { <-ctx.Done() }

// Statuses are the connections this process holds, by server id.
func (s *Service) Statuses() map[int64]Status { return nil }

// Describe implements prometheus.Collector.
func (s *Service) Describe(chan<- *prometheus.Desc) {}

// Collect implements prometheus.Collector.
func (s *Service) Collect(chan<- prometheus.Metric) {}

// Jellyfin is the connection to a server through the client.
func Jellyfin(*jellyfin.Client) Connection { return nil }
