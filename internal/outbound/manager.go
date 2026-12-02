package outbound

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/time/rate"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
)

// Registry reads upstreams. It is read on every request, so a change applies to
// the next one.
type Registry interface {
	Upstream(ctx context.Context, id int64) (upstream.Record, error)
}

// States keeps what was learned about each upstream across restarts.
type States interface {
	LoadState(ctx context.Context, id int64) (upstream.State, error)
	SaveState(ctx context.Context, id int64, s upstream.State) error
}

// Clock is the time source for holds, quotas, breakers and retry waits.
type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

// Events receives what other parts of the service act on.
type Events interface {
	// Refused reports a request the address policy stopped.
	Refused(ctx context.Context, id int64)
	// Unhealthy reports an upstream entering a failure state, once (B10).
	Unhealthy(ctx context.Context, id int64, outcome upstream.Outcome)
}

// ManagerConfig is what a Manager is built from. Registry, States, Secrets and
// MACs are required.
type ManagerConfig struct {
	Registry  Registry
	States    States
	Secrets   *secretbox.Ring
	MACs      *mac.Ring
	Clock     Clock
	Events    Events
	Metrics   prometheus.Registerer
	Logger    *slog.Logger
	Resolver  Resolver
	Version   string
	InstallID string // identifies this install to Jellyfin
	Contact   string // replaces the project URL in the User-Agent
}

// Manager is the one way to call an upstream: callers name it by id and never
// see its URL or credential. Limits are held in memory and assume one replica.
type Manager struct {
	cfg     ManagerConfig
	metrics *metrics

	mu      sync.Mutex
	entries map[int64]*entry
}

const projectURL = "https://github.com/vavallee/tallyfin"

// NewManager builds a Manager.
func NewManager(cfg ManagerConfig) (*Manager, error) {
	if cfg.Registry == nil || cfg.States == nil || cfg.Secrets == nil || cfg.MACs == nil {
		return nil, errors.New("a registry, a state store, secrets and MAC keys are required")
	}
	if cfg.Clock == nil {
		cfg.Clock = systemClock{}
	}
	if cfg.Events == nil {
		cfg.Events = noEvents{}
	}
	if cfg.Metrics == nil {
		cfg.Metrics = prometheus.NewRegistry()
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Contact == "" {
		cfg.Contact = projectURL
	}
	m := &Manager{cfg: cfg, entries: map[int64]*entry{}}
	var err error
	m.metrics, err = newMetrics(cfg.Metrics, m)
	return m, err
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type noEvents struct{}

func (noEvents) Refused(context.Context, int64)                     {}
func (noEvents) Unhealthy(context.Context, int64, upstream.Outcome) {}

// entry is the in-memory side of one upstream.
type entry struct {
	mu          sync.Mutex // guards everything below
	loaded      bool
	state       upstream.State
	policy      upstream.Policy
	fingerprint string
	client      *Client
	slots       chan struct{}
	limiter     *rate.Limiter
}

// target is one upstream, ready for one call.
type target struct {
	id      int64
	kind    string
	base    *url.URL
	policy  upstream.Policy
	secret  string
	header  http.Header // credential and User-Agent
	entry   *entry
	client  *Client
	slots   chan struct{}
	limiter *rate.Limiter
}

func (m *Manager) entry(id int64) *entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[id] == nil {
		m.entries[id] = &entry{}
	}
	return m.entries[id]
}

// prepare is the "not configured" step (B25): it reads the upstream and its
// credential and builds nothing that can send unless both are complete.
func (m *Manager) prepare(ctx context.Context, id int64) (*target, error) {
	record, err := m.cfg.Registry.Upstream(ctx, id)
	if errors.Is(err, upstream.ErrNoUpstream) {
		return nil, failed(id, upstream.NotConfigured, err)
	}
	if err != nil {
		return nil, fmt.Errorf("read upstream %d: %w", id, err)
	}
	base, policy, err := parseRecord(record)
	if err != nil {
		return nil, m.badRecord(ctx, id, err)
	}
	t := &target{id: id, kind: record.Kind, base: base, policy: policy, header: http.Header{}}
	t.header.Set("User-Agent", "tallyfin/"+m.cfg.Version+" (+"+m.cfg.Contact+")")
	if err := m.addCredential(t, record); err != nil {
		return nil, failed(id, upstream.NotConfigured, err)
	}
	return t, m.attach(ctx, t, record)
}

func (m *Manager) badRecord(ctx context.Context, id int64, err error) error {
	if errors.Is(err, netpolicy.ErrAddressRefused) {
		m.cfg.Events.Refused(ctx, id)
		return failed(id, upstream.Refused, err)
	}
	return failed(id, upstream.NotConfigured, err)
}

// parseRecord validates the stored URL again before it is used.
func parseRecord(record upstream.Record) (*url.URL, upstream.Policy, error) {
	valid, err := netpolicy.ParseURL(record.BaseURL, record.AddressPolicy)
	if err != nil {
		return nil, upstream.Policy{}, err
	}
	base, err := url.Parse(valid.String())
	if err != nil {
		return nil, upstream.Policy{}, err
	}
	port := uint16(80)
	if base.Scheme == "https" {
		port = 443
	}
	if explicit, err := strconv.ParseUint(base.Port(), 10, 16); err == nil {
		port = uint16(explicit)
	}
	policy, err := upstream.PolicyFor(record.Kind, record.Overrides, port)
	return base, policy, err
}

// addCredential decrypts the secret and puts it where its type says.
func (m *Manager) addCredential(t *target, record upstream.Record) error {
	if record.CredentialType == "" {
		if t.policy.NeedsCredential {
			return errors.New("no credential")
		}
		return nil
	}
	plain, err := m.cfg.Secrets.Open(
		secretbox.Sealed{KeyID: record.KeyID, Ciphertext: record.Ciphertext},
		secretbox.Binding{Type: record.CredentialType, OwnerID: record.ID})
	if err != nil {
		return err
	}
	t.secret = string(plain)
	if record.CredentialType != "jellyfin_api_key" {
		return fmt.Errorf("unknown credential type %q", record.CredentialType)
	}
	t.header.Set("Authorization", fmt.Sprintf(
		`MediaBrowser Client="tallyfin", Device="tallyfin", DeviceId="%s", Version="%s", Token="%s"`,
		m.cfg.InstallID, m.cfg.Version, t.secret))
	return nil
}

// attach gives t the shared client, limits and state of its upstream,
// rebuilding the first two when the policy has changed.
func (m *Manager) attach(ctx context.Context, t *target, record upstream.Record) error {
	e := m.entry(t.id)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := m.loadState(ctx, t, e); err != nil {
		return err
	}
	fingerprint := fmt.Sprintf("%q %+v", record.AddressPolicy, t.policy)
	if e.fingerprint != fingerprint {
		client, err := NewClient(clientConfig(record.AddressPolicy, t.policy, m.cfg.Resolver))
		if err != nil {
			return failed(t.id, upstream.NotConfigured, err)
		}
		if e.client != nil {
			e.client.http.CloseIdleConnections()
		}
		e.client, e.fingerprint, e.policy = client, fingerprint, t.policy
		e.slots = make(chan struct{}, t.policy.Concurrency)
		e.limiter = rate.NewLimiter(rate.Limit(t.policy.RatePerSecond), t.policy.Burst)
	}
	t.entry, t.client, t.slots, t.limiter = e, e.client, e.slots, e.limiter
	return nil
}

func clientConfig(address netpolicy.Policy, p upstream.Policy, resolver Resolver) Config {
	cfg := Config{
		Policy: address, AllowedPorts: p.AllowedPorts, Timeout: p.Timeout, BodyCap: p.BodyCap, Resolver: resolver,
		Redirects: Redirects{SameOrigin: p.SameOriginHops > 0, MaxHops: p.SameOriginHops},
	}
	if p.CABundle != "" {
		cfg.CABundle = []byte(p.CABundle)
	}
	return cfg
}

// loadState reads the stored state once, and forgets holds, quota and breaker
// that belong to a credential since replaced. The caller holds e.mu.
func (m *Manager) loadState(ctx context.Context, t *target, e *entry) error {
	if !e.loaded {
		state, err := m.cfg.States.LoadState(ctx, t.id)
		if err != nil {
			return fmt.Errorf("read the state of upstream %d: %w", t.id, err)
		}
		e.state, e.loaded = state, true
	}
	var credential []byte
	if t.secret != "" {
		credential = m.cfg.MACs.Sum(mac.UpstreamState, []byte(t.secret)).MAC
	}
	if e.state.CredentialMAC != nil && !slices.Equal(e.state.CredentialMAC, credential) {
		e.state = upstream.State{LastSuccess: e.state.LastSuccess, LastFailure: e.state.LastFailure}
	}
	e.state.CredentialMAC = credential
	return nil
}

// requestURL joins a path to the base URL. The path cannot change the host or
// climb out of the base path.
func (t *target) requestURL(req Request) (string, error) {
	decoded, err := url.PathUnescape(req.Path)
	unsafe := err != nil || !strings.HasPrefix(req.Path, "/") || strings.HasPrefix(req.Path, "//") ||
		strings.ContainsAny(req.Path, "?#")
	segments := strings.Split(decoded, "/")
	if unsafe || slices.Contains(segments, ".") || slices.Contains(segments, "..") {
		return "", errors.New("the request path is not a plain absolute path")
	}
	u := *t.base
	u.Path += req.Path
	u.RawQuery = url.Values(req.Query).Encode()
	return u.String(), nil
}
