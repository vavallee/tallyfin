// Package web serves the HTTP API and the web app.
package web

import (
	"context"
	"log/slog"

	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/version"
)

// Check reports why the service cannot serve, or nil.
type Check func(context.Context) error

type Deps struct {
	Version version.Info
	Logger  *slog.Logger
	Ready   map[string]Check
}

func Routes(Deps) []inbound.Route { return nil }

func WritableDir(string) Check { return func(context.Context) error { return nil } }
