package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/config"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/images"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/jobs"
	"github.com/vavallee/tallyfin/internal/live"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
	"github.com/vavallee/tallyfin/internal/serversync"
	"github.com/vavallee/tallyfin/internal/settings"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/version"
	"github.com/vavallee/tallyfin/internal/web"
	"github.com/vavallee/tallyfin/internal/webui"
)

// shutdownTimeout is longer than a handler may run, so requests in flight can
// finish.
const shutdownTimeout = inbound.HandlerDeadline + 5*time.Second

// component is one part of the service. start returns once it is running.
type component struct {
	name  string
	start func(context.Context) error
	stop  func(context.Context) error
}

// parts are the components in the order they start.
type parts struct{ database, jobs, ingest, http component }

// lifecycle starts the parts, waits for ctx to end or a part to fail, and
// stops what started in reverse order, so HTTP drains first and the database
// closes last (docs/ARCHITECTURE.md 6.3, B37).
func lifecycle(ctx context.Context, p parts, failed <-chan error) error {
	var started []component
	var err error
	for _, c := range []component{p.database, p.jobs, p.ingest, p.http} {
		if startErr := c.start(ctx); startErr != nil {
			err = fmt.Errorf("start %s: %w", c.name, startErr)
			break
		}
		started = append(started, c)
	}
	if err == nil {
		select {
		case <-ctx.Done():
		case err = <-failed:
		}
	}
	stopping, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	for _, c := range slices.Backward(started) {
		if stopErr := c.stop(stopping); stopErr != nil {
			err = errors.Join(err, fmt.Errorf("stop %s: %w", c.name, stopErr))
		}
	}
	return err
}

// service holds what the parts share.
type service struct {
	cfg     config.Config
	log     *slog.Logger
	console io.Writer
	auth    *auth.Service
	audit   *audit.Recorder
	pool    *pgxpool.Pool
	server  *http.Server
	failed  chan error
	jobs    *jobs.Runner
	level   *slog.LevelVar

	settings  *settings.Service
	manager   *outbound.Manager
	install   string
	ingest    *ingest.Service
	endIngest func()
	broker    *live.Broker
	images    *images.Service
	servers   *servers.Service
	sync      *serversync.Service
	catalogue *catalogue.Service
	metrics   *prometheus.Registry
}

func serve(ctx context.Context, env config.LookupFunc, std streams) error {
	cfg, err := config.Load(env)
	if err != nil {
		return err
	}
	s := &service{cfg: cfg, level: new(slog.LevelVar), console: std.console, failed: make(chan error, 1)}
	s.level.Set(cfg.LogLevel)
	s.log = newLogger(std.out, s.level, cfg.LogMaskUsernames)
	if s.metrics, err = newRegistry(version.Current()); err != nil {
		return err
	}
	err = lifecycle(ctx, parts{
		database: component{"database", s.openDatabase, s.closeDatabase},
		jobs:     component{"jobs", s.startJobs, s.stopJobs},
		ingest:   component{"ingest", s.startIngest, s.stopIngest},
		http:     component{"http", s.listen, s.drain},
	}, s.failed)
	if err == nil {
		s.log.Info("stopped")
	}
	return err
}

func (s *service) openDatabase(ctx context.Context) error {
	pool, err := store.Open(ctx, string(s.cfg.DatabaseURL.Reveal()))
	if err != nil {
		return err
	}
	if err := s.prepareSchema(ctx, pool); err != nil {
		pool.Close()
		return err
	}
	keys, err := mac.NewRing(s.cfg.SessionKey.Reveal())
	if err != nil {
		pool.Close()
		return err
	}
	if s.settings, err = newSettings(pool, s.cfg.Keyring); err != nil {
		pool.Close()
		return err
	}
	accounts := store.NewAccounts(pool)
	if !s.cfg.StoreAddresses {
		accounts = accounts.WithoutAddresses()
	}
	s.pool, s.audit = pool, newAudit(pool, s.log, s.cfg.StoreAddresses)
	if s.servers, err = s.newServers(ctx, keys); err != nil {
		pool.Close()
		return err
	}
	s.auth = newAuth(accounts, keys, s.cfg.APIEnabled, s.audit)
	s.images = images.New(images.Config{
		Dir: filepath.Join(s.cfg.CacheDir, "images"), Logger: s.log,
		Source: images.Jellyfin(s.servers, s.manager), Enabled: s.cacheImages,
	})
	return nil
}

// newServers wires the Jellyfin servers to the one way out.
func (s *service) newServers(ctx context.Context, keys *mac.Ring) (*servers.Service, error) {
	secrets, err := ringOf(s.cfg.Keyring)
	if err != nil {
		return nil, err
	}
	install, err := store.InstallID(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	upstreams := store.NewUpstreams(s.pool)
	manager, err := outbound.NewManager(outbound.ManagerConfig{
		Registry: upstreams, States: upstreams, Secrets: secrets, MACs: keys,
		Events: audit.Upstreams{Recorder: s.audit}, Metrics: s.metrics, Logger: s.log,
		Version: version.Current().Version, InstallID: install,
	})
	if err != nil {
		return nil, err
	}
	s.manager, s.install = manager, install
	configured := servers.New(store.NewServers(s.pool), upstreams, manager, secrets)
	// s.jobs is started after this and before anything can ask for a sync.
	s.sync = serversync.New(store.NewDirectory(s.pool), configured, manager,
		func(ctx context.Context, dedupe string, payload []byte) (bool, error) {
			return s.jobs.Enqueue(ctx, serversync.Kind, dedupe, payload)
		})
	s.catalogue = catalogue.New(store.NewCatalogue(s.pool), configured, manager,
		func(ctx context.Context, kind, dedupe string, payload []byte) (bool, error) {
			return s.jobs.Enqueue(ctx, kind, dedupe, payload)
		})
	s.sync.LibrariesRead = func(ctx context.Context, serverID int64) {
		// The schedule reads it anyway, should this not be queued.
		if _, err := s.catalogue.Request(ctx, serverID); err != nil {
			s.log.Warn("catalogue sync not queued", "server", serverID, "error", err)
		}
	}
	return configured, nil
}

func newSettings(pool *pgxpool.Pool, keys config.Keyring) (*settings.Service, error) {
	ring, err := ringOf(keys)
	if err != nil {
		return nil, err
	}
	return settings.New(settings.Definitions(), store.NewSettings(pool), ring)
}

// prepareSchema applies pending migrations, or, when the service's role may
// not, refuses to start unless there are none.
func (s *service) prepareSchema(ctx context.Context, pool *pgxpool.Pool) error {
	migrator, err := store.Default()
	if err != nil {
		return err
	}
	if !s.cfg.MigrateOnStart {
		report, err := migrator.Check(ctx, pool)
		return errors.Join(err, report.Err())
	}
	applied, err := migrator.Migrate(ctx, pool)
	if len(applied) > 0 {
		s.log.Info("migrations applied", "names", strings.Join(applied, ", "))
	}
	return err
}

func (s *service) closeDatabase(ctx context.Context) error {
	closed := make(chan struct{})
	go func() {
		s.pool.Close() // waits for connections still in use
		close(closed)
	}()
	select {
	case <-closed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *service) router() (*inbound.Router, error) {
	public, err := url.Parse(s.cfg.PublicURL)
	if err != nil {
		return nil, err
	}
	secure := public.Scheme == "https"
	if !secure {
		s.log.Warn("sign-in cookies are not Secure because TALLYFIN_PUBLIC_URL is plain http; " +
			"anyone who can read the network can take a session")
	}
	deps := web.Deps{
		Version:          version.Current(),
		Logger:           s.log,
		Ready:            map[string]web.Check{"database": s.pool.Ping, "cache": web.WritableDir(s.cfg.CacheDir)},
		Auth:             s.auth,
		SecureCookie:     secure,
		LogSignInAddress: s.cfg.LogSignInAddress,
		Audit:            s.audit,
		Schedules:        s.jobs.Schedules,
		LogLevel:         s.level,
		Settings:         s.settings,
		Servers:          s.servers,
		Sync:             s.sync,
		Catalogue:        s.catalogue,
		History:          store.NewHistory(s.pool),
		Statistics:       store.NewHistory(s.pool),
		Regroup: func(ctx context.Context) (bool, error) {
			return s.jobs.Enqueue(ctx, regroupJob, regroupJob, nil)
		},
		Metrics:         s.metrics,
		MetricsNetworks: s.cfg.MetricsNetworks,
		Activity:        s.ingest,
		Broker:          s.broker,
		Links:           store.NewLinks(s.pool),
		Users:           store.NewLinks(s.pool),
		Images:          s.images,
	}
	return inbound.New(inbound.Config{
		Routes:         web.Routes(deps),
		Fallback:       webui.Handler(webui.Files()),
		Logger:         s.log,
		TrustedProxies: s.cfg.TrustedProxies,
		AllowedHosts:   s.cfg.Hosts(),
		HSTS:           secure,
		PublicOrigin:   public.Scheme + "://" + public.Host,
		Authenticate:   deps.Authenticate,
		VerifyCSRF:     deps.VerifyCSRF,
		SetupComplete:  s.auth.SetupComplete,
		Audit:          deps.RecordAudit,
		Metrics:        s.metrics,
		// The Host allowlist guards what asks for no credential. When it cannot
		// be told whether there is an owner, it stays.
		CredentialLess: func(ctx context.Context) bool {
			complete, err := s.auth.SetupComplete(ctx)
			return err != nil || !complete
		},
	})
}

// offerSetup shows the setup token to whoever runs the service, while there is
// no owner. It goes to the console and never to the log (C12).
func (s *service) offerSetup(ctx context.Context) error {
	token, err := s.auth.NewSetupToken(ctx)
	if err != nil || token == "" {
		return err
	}
	_, err = fmt.Fprintf(s.console, "No owner account yet. Create it with this token (a restart replaces it).\nsetup token: %s\n", token)
	return err
}

// listen binds before returning, so an address in use is a failure to start.
func (s *service) listen(ctx context.Context) error {
	router, err := s.router()
	if err != nil {
		return err
	}
	if err := s.offerSetup(ctx); err != nil {
		return err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.cfg.HTTPAddr)
	if err != nil {
		return err
	}
	s.server = inbound.NewServer(s.cfg.HTTPAddr, router)
	s.server.ErrorLog = slog.NewLogLogger(s.log.Handler(), slog.LevelWarn) // through the redactor
	go func() {
		if err := s.server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			s.failed <- err
		}
	}()
	s.log.Info("listening", "address", listener.Addr().String(), "version", version.Current().String())
	return nil
}

// drain stops accepting and waits for requests in flight.
func (s *service) drain(ctx context.Context) error {
	if err := s.server.Shutdown(ctx); err != nil {
		return errors.Join(err, s.server.Close())
	}
	return nil
}

// healthcheck asks the service on this host whether it is ready. It is what a
// container's health check runs, so it needs only the listen address.
func healthcheck(ctx context.Context, env config.LookupFunc) error {
	addr, err := config.HTTPAddr(env)
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" || net.ParseIP(host).IsUnspecified() {
		host = "127.0.0.1"
	}
	client, err := outbound.NewClient(outbound.Config{
		Policy: netpolicy.OperatorService, Timeout: 5 * time.Second, BodyCap: 4 << 10,
	})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	if response.Status != http.StatusOK {
		return fmt.Errorf("not ready: status %d", response.Status)
	}
	return nil
}

const (
	// brokerHistory is how many events a client that lost its connection can
	// still be told of; brokerBuffer how many it may hold unread.
	brokerHistory = 1024
	brokerBuffer  = 256
)

// cacheImages is the setting of that name; on when it cannot be read.
func (s *service) cacheImages(ctx context.Context) bool {
	value, err := s.settings.Value(ctx, settings.ImagesCache)
	keep, ok := value.(bool)
	return err != nil || !ok || keep
}

// grouping is the history settings; the defaults when they cannot be read.
func (s *service) grouping(ctx context.Context) play.Grouping {
	g := play.Grouping{On: true, ResumeTolerance: play.DefaultSettings().ResumeTolerance}
	if value, err := s.settings.Value(ctx, settings.GroupHistory); err == nil {
		if on, ok := value.(bool); ok {
			g.On = on
		}
	}
	if value, err := s.settings.Value(ctx, settings.ResumeToleranceSeconds); err == nil {
		if seconds, ok := value.(int64); ok {
			g.ResumeTolerance = time.Duration(seconds) * time.Second
		}
	}
	return g
}

// activityRefresh is the setting of that name; the default when it cannot be read.
func (s *service) activityRefresh(ctx context.Context) time.Duration {
	value, err := s.settings.Value(ctx, settings.ActivityRefreshSeconds)
	seconds, ok := value.(int64)
	if err != nil || !ok {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

// startIngest starts the workers that read the servers. They run until stopIngest.
func (s *service) startIngest(ctx context.Context) error {
	s.broker = live.New(brokerHistory, brokerBuffer)
	s.ingest = ingest.New(ingest.Config{
		Servers: s.servers, Store: store.NewIngest(s.pool), Excluder: s.sync, InstallID: s.install,
		KeepAddresses: s.cfg.StoreAddresses, Logger: s.log, Broker: s.broker, Refresh: s.activityRefresh,
		Grouping: s.grouping,
		Connect: func(server servers.Server) ingest.Connection {
			return ingest.Jellyfin(jellyfin.New(s.manager, server.UpstreamID))
		},
	})
	if err := s.metrics.Register(s.ingest); err != nil {
		return err
	}
	running, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.ingest.Run(running)
	}()
	s.endIngest = func() {
		cancel()
		<-done
	}
	return nil
}

// stopIngest ends the workers, which leave open plays open: the next start
// takes them up (docs/ARCHITECTURE.md 5.2).
func (s *service) stopIngest(ctx context.Context) error {
	stopped := make(chan struct{})
	go func() {
		s.endIngest()
		close(stopped)
	}()
	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
