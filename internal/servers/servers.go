// Package servers adds, changes, tests and removes the Jellyfin servers
// (docs/ARCHITECTURE.md 2.7, 4.1). A server's address and API key live in its
// upstream; nothing here returns the key.
package servers

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
)

const (
	kind           = "jellyfin"
	credentialType = "jellyfin_api_key" //nolint:gosec // G101: names a credential type
	maxName        = 100
	discardTimeout = 5 * time.Second
)

// Server is a configured Jellyfin server.
type Server struct {
	ID, UpstreamID int64
	Name           string // what the administrator calls it
	SystemID       string // the server's own identity, unique
	ServerName     string
	Version        string
	URL            string
	DeepLinkURL    string // where a browser opens it; empty when not set
	Thresholds     jellyfin.Configuration
	LocalSubnets   []string
	// PlaintextPublic: the key crosses a public network unencrypted.
	PlaintextPublic bool
	Created         time.Time
}

// Refusals.
var (
	ErrNotFound        = errors.New("no such server")
	ErrExists          = errors.New("this Jellyfin server is already configured")
	ErrHasHistory      = errors.New("the server has history, which removing it would orphan")
	ErrDifferentServer = errors.New("that address and key reach a different Jellyfin server")
)

// Invalid says what is wrong with one field of a request.
type Invalid struct{ Field, Message string }

func (e *Invalid) Error() string { return e.Field + ": " + e.Message }

// Unreachable is a server that could not be used as given. Message is the
// sanitised first line of its answer, or says what happened (B8).
type Unreachable struct {
	Outcome upstream.Outcome
	Message string
}

func (e *Unreachable) Error() string { return "the server could not be used: " + string(e.Outcome) }

// Store keeps servers.
type Store interface {
	Add(ctx context.Context, s Server, deepLink netpolicy.URL) (int64, error)
	Update(ctx context.Context, s Server, deepLink netpolicy.URL) error
	List(ctx context.Context) ([]Server, error)
	Get(ctx context.Context, id int64) (Server, error)
	Delete(ctx context.Context, id int64) error
}

// Upstreams keeps where a server is and the key for it.
type Upstreams interface {
	Create(ctx context.Context, kind string, base netpolicy.URL, address netpolicy.Policy, overrides []byte) (int64, error)
	SetCredential(ctx context.Context, id int64, kind, keyID string, ciphertext []byte) error
	Upstream(ctx context.Context, id int64) (upstream.Record, error)
	LoadState(ctx context.Context, id int64) (upstream.State, error)
	Delete(ctx context.Context, id int64) error
}

// Gateway is what the service asks of outbound.Manager.
type Gateway interface {
	jellyfin.API
	PlaintextToPublic(ctx context.Context, id int64) (bool, error)
}

// Service manages servers.
type Service struct {
	store     Store
	upstreams Upstreams
	gateway   Gateway
	secrets   *secretbox.Ring
}

// New returns a Service.
func New(store Store, upstreams Upstreams, gateway Gateway, secrets *secretbox.Ring) *Service {
	return &Service{store, upstreams, gateway, secrets}
}

// List returns every server.
func (s *Service) List(ctx context.Context) ([]Server, error) { return s.store.List(ctx) }

// Get returns one server.
func (s *Service) Get(ctx context.Context, id int64) (Server, error) { return s.store.Get(ctx, id) }

// Delete removes a server and forgets its key.
func (s *Service) Delete(ctx context.Context, id int64) error { return s.store.Delete(ctx, id) }

// Input is a server to add.
type Input struct{ Name, URL, APIKey, DeepLinkURL string }

// apiKey is what may go into the Authorization header: no quote, space or
// control character.
var apiKey = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,256}$`)

func checkKey(key string) error {
	if !apiKey.MatchString(key) {
		return &Invalid{"apiKey", "Enter the API key as Jellyfin shows it."}
	}
	return nil
}

func parseURL(field, raw string) (netpolicy.URL, error) {
	u, err := netpolicy.ParseURL(raw, netpolicy.OperatorService)
	if err != nil {
		return netpolicy.URL{}, &Invalid{field, err.Error()}
	}
	return u, nil
}

// deepLink is parseURL for the optional address.
func deepLink(raw string) (netpolicy.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return netpolicy.URL{}, nil
	}
	return parseURL("deepLinkUrl", raw)
}

func checkName(name string) error {
	if utf8.RuneCountInString(name) > maxName {
		return &Invalid{"name", fmt.Sprintf("At most %d characters.", maxName)}
	}
	return nil
}

// Add connects to a server and saves it only if the key works.
func (s *Service) Add(ctx context.Context, in Input) (Server, error) {
	base, errURL := parseURL("url", in.URL)
	link, errLink := deepLink(in.DeepLinkURL)
	name := strings.TrimSpace(in.Name)
	if err := errors.Join(errURL, checkKey(in.APIKey), errLink, checkName(name)); err != nil {
		return Server{}, first(err)
	}
	found, err := s.connect(ctx, base, in.APIKey, nil)
	if err != nil {
		return Server{}, err
	}
	found.DeepLinkURL, found.Name = link.String(), name
	if found.Name == "" {
		found.Name = found.ServerName
	}
	id, err := s.store.Add(ctx, found, link)
	if err != nil {
		s.discard(ctx, found.UpstreamID)
		return Server{}, err
	}
	return s.store.Get(ctx, id)
}

// first is the first of joined errors, so that one field is reported at a time.
func first(err error) error {
	var invalid *Invalid
	if errors.As(err, &invalid) {
		return invalid
	}
	return err
}

// connect saves an upstream for the address and key, and reads through it what
// is kept about a server. The upstream is removed again if that fails.
func (s *Service) connect(ctx context.Context, base netpolicy.URL, key string, overrides []byte) (found Server, err error) {
	id, err := s.upstreams.Create(ctx, kind, base, netpolicy.OperatorService, overrides)
	if err != nil {
		return Server{}, err
	}
	defer func() {
		if err != nil {
			s.discard(ctx, id)
		}
	}()
	sealed, err := s.secrets.Seal([]byte(key), secretbox.Binding{Type: credentialType, OwnerID: id})
	if err != nil {
		return Server{}, err
	}
	if err := s.upstreams.SetCredential(ctx, id, credentialType, sealed.KeyID, sealed.Ciphertext); err != nil {
		return Server{}, err
	}
	return s.read(ctx, id, base.String())
}

func (s *Service) read(ctx context.Context, upstreamID int64, base string) (Server, error) {
	client := jellyfin.New(s.gateway, upstreamID)
	info, err := client.TestConnection(ctx)
	if err != nil {
		return Server{}, unreachable(err)
	}
	thresholds, err := client.Configuration(ctx)
	if err != nil {
		return Server{}, unreachable(err)
	}
	network, err := client.Network(ctx)
	if err != nil {
		return Server{}, unreachable(err)
	}
	plaintext, err := s.gateway.PlaintextToPublic(ctx, upstreamID)
	return Server{
		UpstreamID: upstreamID, URL: base, SystemID: info.ID, ServerName: info.ServerName, Version: info.Version,
		Thresholds: thresholds, LocalSubnets: network.LocalNetworkSubnets, PlaintextPublic: plaintext,
	}, err
}

// unreachable turns a failure to talk to the server into what the
// administrator is told. Other errors, such as the database's, pass.
func unreachable(err error) error {
	if errors.Is(err, jellyfin.ErrUnsupportedVersion) {
		return err
	}
	var failure *outbound.Error
	if !errors.As(err, &failure) {
		return err
	}
	message := failure.Detail
	if message == "" {
		message = "The request ended as " + string(failure.Outcome) + "."
	}
	return &Unreachable{failure.Outcome, message}
}

// discard removes an upstream nothing came of, even if the caller has gone.
// One left behind is unused.
func (s *Service) discard(ctx context.Context, upstreamID int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discardTimeout)
	defer cancel()
	_ = s.upstreams.Delete(ctx, upstreamID)
}

// Change is what to change; nil leaves a field.
type Change struct{ Name, URL, APIKey, DeepLinkURL *string }

// Update changes a server. A new address or key is tried first and must reach
// the same server. A new address needs the key again: the stored one never
// follows it, or whoever can change the address could collect it.
func (s *Service) Update(ctx context.Context, id int64, change Change) (Server, error) {
	current, err := s.store.Get(ctx, id)
	if err != nil {
		return Server{}, err
	}
	next := current
	link, err := changeLabels(&next, change)
	if err != nil {
		return Server{}, err
	}
	if next, err = s.reconnect(ctx, next, change); err != nil {
		return Server{}, err
	}
	if err := s.store.Update(ctx, next, link); err != nil {
		if next.UpstreamID != current.UpstreamID {
			s.discard(ctx, next.UpstreamID)
		}
		return Server{}, err
	}
	return s.store.Get(ctx, id)
}

// changeLabels applies the changes that need no connection.
func changeLabels(next *Server, change Change) (netpolicy.URL, error) {
	if change.Name != nil {
		name := strings.TrimSpace(*change.Name)
		if name == "" {
			return netpolicy.URL{}, &Invalid{"name", "A server needs a name."}
		}
		if err := checkName(name); err != nil {
			return netpolicy.URL{}, err
		}
		next.Name = name
	}
	if change.DeepLinkURL != nil {
		next.DeepLinkURL = *change.DeepLinkURL
	}
	link, err := deepLink(next.DeepLinkURL)
	next.DeepLinkURL = link.String()
	return link, err
}

// reconnect moves the server to a new upstream when the address or key changes.
func (s *Service) reconnect(ctx context.Context, server Server, change Change) (Server, error) {
	address := server.URL
	if change.URL != nil {
		address = *change.URL
	}
	base, err := parseURL("url", address)
	if err != nil {
		return Server{}, err
	}
	if change.APIKey == nil {
		if base.String() != server.URL {
			return Server{}, &Invalid{"apiKey", "Enter the API key again to change the address."}
		}
		return server, nil
	}
	if err := checkKey(*change.APIKey); err != nil {
		return Server{}, err
	}
	record, err := s.upstreams.Upstream(ctx, server.UpstreamID)
	if err != nil {
		return Server{}, err
	}
	found, err := s.connect(ctx, base, *change.APIKey, record.Overrides)
	if err != nil {
		return Server{}, err
	}
	if found.SystemID != server.SystemID {
		s.discard(ctx, found.UpstreamID)
		return Server{}, ErrDifferentServer
	}
	found.ID, found.Name, found.DeepLinkURL, found.Created = server.ID, server.Name, server.DeepLinkURL, server.Created
	return found, nil
}

// Result is what a connection test found. Outcome is an upstream outcome, or
// "unsupported_version" or "different_server".
type Result struct {
	Outcome, Detail, Version, ServerName string
}

// Test tries a server's address and key now, whatever holds there are (B9),
// and saves nothing.
func (s *Service) Test(ctx context.Context, id int64) (Result, error) {
	server, err := s.store.Get(ctx, id)
	if err != nil {
		return Result{}, err
	}
	info, err := jellyfin.New(s.gateway, server.UpstreamID).TestConnection(ctx)
	var failed *Unreachable
	switch {
	case errors.Is(err, jellyfin.ErrUnsupportedVersion):
		return Result{Outcome: "unsupported_version", Version: info.Version}, nil
	case errors.As(unreachable(err), &failed):
		return Result{Outcome: string(failed.Outcome), Detail: failed.Message}, nil
	case err != nil:
		return Result{}, err
	case info.ID != server.SystemID:
		return Result{Outcome: "different_server", Version: info.Version, ServerName: info.ServerName}, nil
	}
	return Result{Outcome: string(upstream.OK), Version: info.Version, ServerName: info.ServerName}, nil
}

// Status is what the last calls to a server found.
type Status = upstream.State

// Status returns it. A server never called has the zero Status.
func (s *Service) Status(ctx context.Context, id int64) (Status, error) {
	server, err := s.store.Get(ctx, id)
	if err != nil {
		return Status{}, err
	}
	return s.upstreams.LoadState(ctx, server.UpstreamID)
}
