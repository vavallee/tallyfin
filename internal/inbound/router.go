package inbound

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/domain/authz"
)

const (
	// HandlerDeadline bounds the work of one request. It is shorter than
	// WriteTimeout so there is time left to answer (B26).
	HandlerDeadline = 20 * time.Second
	// WriteTimeout is the server's limit on writing a response.
	WriteTimeout = 30 * time.Second
	// DefaultBodyCap is the largest request body a route accepts unless it
	// says otherwise.
	DefaultBodyCap = 64 << 10

	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	idleTimeout       = 2 * time.Minute
	maxHeaderBytes    = 64 << 10
)

// Handler answers a request. A returned error becomes a problem document; only
// a *Problem reaches the caller as written.
type Handler func(w http.ResponseWriter, r *http.Request) error

// Route is one endpoint and the rules enforced for it.
type Route struct {
	Method, Path string
	Handle       Handler
	Roles        []authz.Role // roles besides admin that may call it
	Scope        authz.Scope  // what a token needs; empty refuses every token
	Data         authz.Data   // whose rows it touches; required unless public
	BodyCap      int64        // DefaultBodyCap when zero
	Self         bool         // changes only the caller's own account, so a viewer may
	DuringSetup  bool         // answers before the owner account exists
	Limit        Limit        // calls an account may make
	AddressLimit Limit        // calls a client address may make
	AnyHost      bool         // answer whatever Host names, for health probes
	Audit        string       // audit action recorded for each call
	// Stream says the response goes on until the client leaves: no deadline
	// ends it, and the handler extends the write deadline as it writes. Only a
	// GET may stream.
	Stream bool
	// Networks may call the route without a credential.
	Networks []netip.Prefix
}

// Access is the part of the declaration that says who may call the route.
func (r Route) Access() authz.Route {
	return authz.Route{Method: r.Method, Path: r.Path, Roles: r.Roles, Scope: r.Scope, Data: r.Data, Self: r.Self,
		Networks: len(r.Networks) > 0}
}

// AuditEvent is a call to a route that declares an audit action.
type AuditEvent struct {
	Action    string
	Status    int
	RequestID string
	Client    Client
	Subject   Subject // what the handler said it was about
}

// Subject is what a handler knows about an audited call that the request does
// not show.
type Subject struct {
	AccountID int64  // the account concerned, when no credential names one
	Method    string // how that account was proven
	Target    string // what was acted on
}

// Config is what a Router is built from.
type Config struct {
	Routes []Route
	// Fallback answers a GET or HEAD that no route matches, outside /api: the
	// web app. Nil means such a request is not found.
	Fallback http.Handler
	// SetupComplete reports whether the owner account exists. Until it does,
	// only routes marked DuringSetup answer. Nil means no setup gate.
	SetupComplete func(context.Context) (bool, error)
	// VerifyCSRF reports whether a request made with a session cookie shows it
	// came from this application. Nil refuses every such unsafe request.
	VerifyCSRF   func(*http.Request) bool
	PublicOrigin string // the scheme://host[:port] browsers reach this server on
	// Authenticate returns who sent a request: the zero Principal when it
	// carries no credential, ErrBadCredential when the one it carries is not
	// valid. Nil means every request is anonymous.
	Authenticate   func(*http.Request) (authz.Principal, error)
	Logger         *slog.Logger
	TrustedProxies []netip.Prefix // peers whose forwarded headers are believed
	AllowedHosts   []string       // names answered to while no credential is asked for
	// CredentialLess reports whether requests can succeed without a
	// credential the browser must hold: during setup and behind a proxy that
	// asserts identity. Nil means yes.
	CredentialLess func(context.Context) bool
	HSTS           bool // set when the public URL is https
	Audit          func(context.Context, AuditEvent)
	Metrics        prometheus.Registerer // route metrics; none when nil
	Deadline       time.Duration         // HandlerDeadline when zero
	Now            func() time.Time      // the limiters' clock; time.Now when nil
}

type stage struct {
	name string
	wrap func(http.Handler) http.Handler
}

// routeStage is a stage that depends on the route, so it is built into each
// route's handler: what is enforced is the declaration of the route that was
// dispatched to, not of one found by matching the path a second time.
type routeStage struct {
	name string
	wrap func(Route, http.Handler) http.Handler
}

// Router serves the routes behind the fixed middleware chain.
type Router struct {
	cfg         Config
	mux         *chi.Mux
	routes      map[string]Route // by "METHOD pattern"
	hosts       map[string]bool
	stages      []stage
	routeStages []routeStage
	handler     http.Handler
	limits      limiters
	metrics     routeMetrics
}

// New builds a Router.
func New(cfg Config) (*Router, error) {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Deadline == 0 {
		cfg.Deadline = HandlerDeadline
	}
	rt := &Router{cfg: cfg, mux: chi.NewRouter(), routes: map[string]Route{}, hosts: map[string]bool{}, limits: newLimiters(cfg.Now)}
	metrics, err := newRouteMetrics(cfg.Metrics)
	if err != nil {
		return nil, err
	}
	rt.metrics = metrics
	for _, host := range cfg.AllowedHosts {
		rt.hosts[hostName(host)] = true
	}
	rt.mux.NotFound(rt.notFound())
	rt.mux.MethodNotAllowed(rt.refuse(http.StatusMethodNotAllowed, "method_not_allowed"))
	rt.routeStages = []routeStage{
		{"setup", rt.setup},
		{"address_limit", rt.limitAddress},
		{"authenticate", rt.authenticate},
		{"authorize", rt.authorize},
		{"rate_limit", rt.rateLimit},
		{"csrf", rt.csrf},
		{"deadline", rt.deadline},
		{"audit", rt.audit},
	}
	for _, route := range cfg.Routes {
		if err := rt.register(route); err != nil {
			return nil, err
		}
	}
	rt.chain()
	return rt, nil
}

// checkRoute reports what is wrong with a declaration, apart from who may call it.
func checkRoute(route Route, key string) error {
	if route.Handle == nil || !strings.HasPrefix(route.Path, "/") {
		return errors.New("route " + key + " needs a path and a handler")
	}
	if err := authz.Validate(route.Access()); err != nil {
		return err
	}
	if route.Stream && route.Method != http.MethodGet {
		return errors.New("route " + key + ": only a GET may stream")
	}
	if route.Limit != (Limit{}) && authz.Public(route.Method, route.Path) {
		return errors.New("route " + key + ": a limit needs an account to count against")
	}
	for _, limit := range []Limit{route.Limit, route.AddressLimit} {
		if limit != (Limit{}) && (limit.Requests < 1 || limit.Per <= 0 || limit.Burst < 0) {
			return errors.New("route " + key + ": a limit needs requests and a period")
		}
	}
	return nil
}

func (rt *Router) register(route Route) error {
	key := route.Method + " " + route.Path
	if _, declared := rt.routes[key]; declared {
		return fmt.Errorf("route %s is declared twice", key)
	}
	if err := checkRoute(route, key); err != nil {
		return err
	}
	rt.routes[key] = route
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := route.Handle(w, r); err != nil {
			rt.fail(w, r, err)
		}
	})
	for _, s := range slices.Backward(rt.routeStages) {
		handler = s.wrap(route, handler)
	}
	rt.mux.Method(route.Method, route.Path, handler)
	return nil
}

// chain is the middleware order of docs/ARCHITECTURE.md 3.1, outermost first.
// The stages here run for every request; the route stages follow them.
func (rt *Router) chain() {
	rt.stages = []stage{
		{"request_id", rt.requestID},
		{"observe", rt.observe},
		{"forwarded", rt.forwarded},
		{"host", rt.host},
		{"recover", rt.recoverPanics},
		{"security_headers", rt.securityHeaders},
		{"body_cap", rt.bodyCap},
		{"content_type", rt.contentType},
	}
	rt.handler = rt.mux
	for _, s := range slices.Backward(rt.stages) {
		rt.handler = s.wrap(rt.handler)
	}
}

// Stages names the middleware in the order a request meets it.
func (rt *Router) Stages() []string {
	names := make([]string, 0, len(rt.stages)+len(rt.routeStages))
	for _, s := range rt.stages {
		names = append(names, s.name)
	}
	for _, s := range rt.routeStages {
		names = append(names, s.name)
	}
	return names
}

// Registered lists "METHOD pattern" for everything the underlying router
// serves, sorted.
func (rt *Router) Registered() []string {
	var served []string
	// Walk returns only what the callback returns, which is nil.
	_ = chi.Walk(rt.mux, func(method, pattern string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		served = append(served, method+" "+pattern)
		return nil
	})
	slices.Sort(served)
	return served
}

// ServeHTTP implements http.Handler.
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) { rt.handler.ServeHTTP(w, r) }

// notFound answers a request no route matches: with the fallback when it only
// reads and is not for the API, and otherwise with a problem.
func (rt *Router) notFound() http.HandlerFunc {
	refuse := rt.refuse(http.StatusNotFound, "not_found")
	return func(w http.ResponseWriter, r *http.Request) {
		reading := r.Method == http.MethodGet || r.Method == http.MethodHead
		api := r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/")
		if rt.cfg.Fallback == nil || !reading || api {
			refuse(w, r)
			return
		}
		rt.cfg.Fallback.ServeHTTP(w, r)
	}
}

// match returns the declared route a request is for, or the zero Route.
func (rt *Router) match(r *http.Request) Route {
	path := r.URL.RawPath // what chi routes on, when the path has escapes
	if path == "" {
		path = r.URL.Path
	}
	found := chi.NewRouteContext()
	if !rt.mux.Match(found, r.Method, path) {
		return Route{}
	}
	return rt.routes[r.Method+" "+found.RoutePattern()]
}

// NewServer returns an http.Server with every timeout set.
func NewServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      WriteTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
}
