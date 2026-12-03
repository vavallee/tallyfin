// Package web serves the HTTP API and the web app.
package web

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/version"
)

const checkTimeout = 5 * time.Second

// Check reports why the service cannot serve, or nil.
type Check func(context.Context) error

// Deps is what the system routes report on.
type Deps struct {
	Version version.Info
	Logger  *slog.Logger
	Ready   map[string]Check // by name, for the log
}

// Endpoint names one route.
type Endpoint struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// Permitted lists the routes of the table that p may call.
func Permitted(authz.Principal, []inbound.Route) []Endpoint { return nil }

// Routes returns the health and system endpoints.
func Routes(deps Deps) []inbound.Route {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	return []inbound.Route{
		{Method: http.MethodGet, Path: "/healthz", AnyHost: true, Handle: healthz},
		{Method: http.MethodGet, Path: "/readyz", AnyHost: true, Handle: deps.readyz},
		{Method: http.MethodGet, Path: "/api/v1/system/info", Handle: deps.info},
	}
}

type status struct {
	Status string `json:"status"`
}

// healthz says the process is serving.
func healthz(w http.ResponseWriter, _ *http.Request) error {
	return inbound.WriteJSON(w, http.StatusOK, status{"ok"})
}

// readyz says the service can do its work. It has no authentication, so the
// reason goes to the log only.
func (d Deps) readyz(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
	defer cancel()
	for _, name := range slices.Sorted(maps.Keys(d.Ready)) {
		if err := d.Ready[name](ctx); err != nil {
			d.Logger.Warn("not ready", "check", name, "error", err)
			return &inbound.Problem{Status: http.StatusServiceUnavailable, Code: "not_ready"}
		}
	}
	return inbound.WriteJSON(w, http.StatusOK, status{"ready"})
}

func (d Deps) info(w http.ResponseWriter, _ *http.Request) error {
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}{d.Version.Version, d.Version.Commit})
}

// WritableDir checks that a file can be created in dir.
func WritableDir(dir string) Check {
	return func(context.Context) error {
		probe, err := os.CreateTemp(dir, ".tallyfin-ready-*")
		if err != nil {
			return err
		}
		return errors.Join(probe.Close(), os.Remove(probe.Name()))
	}
}
