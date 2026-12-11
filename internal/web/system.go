// Package web serves the HTTP API and the web app.
package web

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/live"
	"github.com/vavallee/tallyfin/internal/servers"
	"github.com/vavallee/tallyfin/internal/serversync"
	"github.com/vavallee/tallyfin/internal/settings"
	"github.com/vavallee/tallyfin/internal/version"
)

const (
	checkTimeout    = 5 * time.Second
	passwordChanges = 5 // per account and hour (ARCHITECTURE.md 3.5)
)

// Check reports why the service cannot serve, or nil.
type Check func(context.Context) error

// Deps is what the system routes report on.
type Deps struct {
	Version version.Info
	Logger  *slog.Logger
	Ready   map[string]Check // by name, for the log

	Auth         *auth.Service
	SecureCookie bool // set when the public URL is https
	// LogSignInAddress puts the client address in the line written for a failed
	// sign-in, for tools that ban addresses.
	LogSignInAddress bool
	Now              func() time.Time // the limiter's clock; time.Now when nil

	Audit     *audit.Recorder
	Schedules func(context.Context) ([]jobs.ScheduleStatus, error)
	// Metrics is what /metrics serves. MetricsNetworks may read it without a
	// credential.
	Metrics         prometheus.Gatherer
	MetricsNetworks []netip.Prefix
	LogLevel        *slog.LevelVar // the logger's level, changeable at run time

	Settings *settings.Service
	Servers  *servers.Service
	Sync     *serversync.Service
	// Catalogue reads the items of the libraries.
	Catalogue *catalogue.Service
	// Regroup queues a regrouping of the history; false when one already waits.
	Regroup func(context.Context) (bool, error)
	// History reads the recorded plays.
	History History
	// Statistics counts them.
	Statistics Statistics

	// Activity is the ingest service, Broker what it announces to, and Links
	// says which Jellyfin users an account may see. Without Activity and
	// Broker the live routes answer 503.
	Activity Activity
	Broker   *live.Broker
	Links    Links
	Users    Users
	// Revalidate is how often an open event stream asks again who it is for;
	// thirty seconds when zero.
	Revalidate time.Duration
	// Images is the artwork cache; without it its routes answer 503.
	Images Images

	signInByName *inbound.Limiter // set by Routes
}

// Endpoint names one route.
type Endpoint struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// Permitted lists the routes of the table that p may call.
func Permitted(p authz.Principal, table []inbound.Route) []Endpoint {
	var permitted []Endpoint
	for _, route := range table {
		if authz.Decide(p, route.Access()) == authz.Allow {
			permitted = append(permitted, Endpoint{route.Method, route.Path})
		}
	}
	return permitted
}

// withGroups adds the routes declared with their handlers to the table.
func (d Deps) withGroups(table []inbound.Route) []inbound.Route {
	return slices.Concat(table, d.serverRoutes(), d.catalogueRoutes(), d.historyRoutes(), d.playRoutes(), d.homeRoutes(), d.statsRoutes(),
		d.activityRoutes(), d.imageRoutes())
}

// Routes returns the health and system endpoints.
func Routes(deps Deps) []inbound.Route {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.LogLevel == nil {
		deps.LogLevel = new(slog.LevelVar)
	}
	deps.signInByName = inbound.NewLimiter(signInLimit, maxNames, deps.Now)
	var table []inbound.Route
	everyone := []authz.Role{authz.Viewer, authz.User}
	// signedIn is a route any account and any token may read.
	signedIn := func(path string, handle inbound.Handler) inbound.Route {
		return inbound.Route{
			Method: http.MethodGet, Path: path, Handle: handle,
			Roles: everyone, Scope: authz.AnyToken, Data: authz.NoData,
		}
	}
	// ownAccount is a change an account makes to itself; no token may.
	ownAccount := func(path, audit string, handle inbound.Handler) inbound.Route {
		return inbound.Route{
			Method: http.MethodPost, Path: path, Handle: handle,
			Roles: everyone, Data: authz.NoData, Self: true, Audit: audit,
		}
	}
	createToken := ownAccount("/api/v1/tokens", "token.created", deps.createToken)
	revokeToken := ownAccount("/api/v1/tokens/{id}", "token.revoked", deps.revokeToken)
	revokeToken.Method = http.MethodDelete
	password := ownAccount("/api/v1/auth/password", "auth.password_changed", deps.changePassword)
	password.Limit = inbound.Limit{Requests: passwordChanges, Per: time.Hour}
	table = []inbound.Route{
		{Method: http.MethodGet, Path: "/healthz", AnyHost: true, DuringSetup: true, Handle: healthz},
		{Method: http.MethodGet, Path: "/readyz", AnyHost: true, DuringSetup: true, Handle: deps.readyz},
		{Method: http.MethodGet, Path: "/api/v1/setup", DuringSetup: true, Handle: deps.setupStatus},
		{Method: http.MethodPost, Path: "/api/v1/setup", DuringSetup: true, Audit: "setup.owner_created", Handle: deps.createOwner,
			AddressLimit: setupLimit},
		{Method: http.MethodPost, Path: "/api/v1/auth/sign-in", Audit: "auth.sign_in", Handle: deps.signIn,
			AddressLimit: signInLimit},
		ownAccount("/api/v1/auth/sign-out", "auth.sign_out", deps.signOut),
		password,
		// No scope: a token cannot see or make tokens.
		{Method: http.MethodGet, Path: "/api/v1/tokens", Handle: deps.listTokens, Roles: everyone, Data: authz.NoData},
		createToken,
		revokeToken,
		{Method: http.MethodGet, Path: "/api/v1/system/jobs", Handle: deps.listJobs,
			Roles: []authz.Role{authz.Viewer}, Scope: "settings:read", Data: authz.NoData},
		{Method: http.MethodGet, Path: "/api/v1/settings", Handle: deps.listSettings,
			Roles: []authz.Role{authz.Viewer}, Scope: "settings:read", Data: authz.NoData},
		{Method: http.MethodPatch, Path: "/api/v1/settings", Handle: deps.patchSettings,
			Scope: "settings:write", Data: authz.NoData, Audit: audit.SettingsChange},
		{Method: http.MethodGet, Path: "/api/v1/system/log", Handle: deps.getLogSettings,
			Roles: []authz.Role{authz.Viewer}, Scope: "settings:read", Data: authz.NoData},
		{Method: http.MethodPut, Path: "/api/v1/system/log", Handle: deps.setLogSettings,
			Scope: "settings:write", Data: authz.NoData, Audit: audit.SettingsChange},
		{Method: http.MethodGet, Path: "/metrics", Handle: metrics(deps.Metrics),
			Roles: []authz.Role{authz.Viewer}, Scope: "metrics:read", Data: authz.NoData,
			Networks: deps.MetricsNetworks},
		{Method: http.MethodGet, Path: "/api/v1/audit", Handle: deps.listAudit,
			Roles: []authz.Role{authz.Viewer}, Scope: "audit:read", Data: authz.AllData},
		signedIn("/api/v1/system/info", deps.info),
		signedIn("/api/v1/me", func(w http.ResponseWriter, r *http.Request) error { return deps.me(w, r, table) }),
		signedIn("/api/v1/openapi.json", openAPI),
	}
	// /me answers from table, so it holds every group.
	table = deps.withGroups(table)
	return table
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
