// Package outbound is the API manager for outbound calls: the only package
// that builds an http.Client, http.Transport or net.Dialer
// (docs/ARCHITECTURE.md section 2).
package outbound

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/redact"
)

// Failures of a request, besides netpolicy.ErrAddressRefused.
var (
	ErrRedirect     = errors.New("redirect refused")
	ErrBodyTooLarge = errors.New("response exceeded the size limit")
	ErrResolve      = errors.New("could not resolve")
	ErrPortRefused  = errors.New("destination port is not allowed")
)

const (
	connectTimeout    = 10 * time.Second
	maxResponseHeader = 64 << 10
)

// Resolver looks up the addresses of a host; *net.Resolver is one.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

var systemResolver Resolver = net.DefaultResolver

// Redirects is a redirect policy. The zero value follows none.
type Redirects struct {
	// SameOrigin follows a GET or HEAD to the same scheme, host and port.
	SameOrigin bool
	MaxHops    int
}

// Config is the transport policy of one destination.
type Config struct {
	Policy       netpolicy.Policy
	AllowedPorts []uint16      // empty allows any
	Timeout      time.Duration // whole request, body included
	BodyCap      int64         // response bytes
	Redirects    Redirects
	CABundle     []byte   // PEM, trusted in addition to the system roots
	Resolver     Resolver // nil uses the system resolver
}

// Response is a completed response with its whole body.
type Response struct {
	Status  int
	Header  http.Header
	Body    []byte
	Outcome upstream.Outcome // set by Manager
}

type connectFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Client sends requests under one Config. It never uses a proxy from the
// environment, which would carry requests past the address checks, and has no
// way to skip certificate verification.
type Client struct {
	cfg     Config
	http    *http.Client
	connect connectFunc // the TCP connect, after every check
}

func (cfg Config) validate() error {
	switch {
	case cfg.Policy != netpolicy.OperatorService && cfg.Policy != netpolicy.Public:
		return fmt.Errorf("unknown address policy %q", cfg.Policy)
	case cfg.Timeout <= 0 || cfg.BodyCap <= 0:
		return errors.New("a timeout and a body cap are required")
	case cfg.Redirects.SameOrigin && cfg.Redirects.MaxHops <= 0:
		return errors.New("following redirects needs a hop cap")
	}
	return nil
}

// NewClient builds a Client, or refuses an incomplete or unsafe Config.
func NewClient(cfg Config) (*Client, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	roots, err := rootPool(cfg.CABundle)
	if err != nil {
		return nil, err
	}
	if cfg.Resolver == nil {
		cfg.Resolver = systemResolver
	}
	dialer := &net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}
	c := &Client{cfg: cfg, connect: dialer.DialContext}
	c.http = &http.Client{
		Timeout:       cfg.Timeout,
		CheckRedirect: c.checkRedirect,
		Transport: &http.Transport{
			DialContext:            c.dial,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			ForceAttemptHTTP2:      true,
			MaxIdleConnsPerHost:    4,
			IdleConnTimeout:        time.Minute,
			TLSHandshakeTimeout:    connectTimeout,
			ExpectContinueTimeout:  time.Second,
			MaxResponseHeaderBytes: maxResponseHeader,
		},
	}
	return c, nil
}

// rootPool returns nil, meaning the system roots, when there is no bundle.
func rootPool(bundle []byte) (*x509.CertPool, error) {
	if bundle == nil {
		return nil, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool() // an image without system roots
	}
	if !pool.AppendCertsFromPEM(bundle) {
		return nil, errors.New("the CA bundle holds no PEM certificate")
	}
	return pool, nil
}

// Do sends req and reads the whole response. Errors are redacted.
func (c *Client) Do(req *http.Request) (*Response, error) {
	if err := netpolicy.CheckTarget(req.URL, c.cfg.Policy); err != nil {
		if req.Body != nil {
			err = errors.Join(err, req.Body.Close())
		}
		return nil, err
	}
	resp, err := c.http.Do(req) //nolint:gosec // G704: this is the guard, every address is checked in dial
	if err != nil {
		return nil, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	// A redirect net/http did not follow, such as one without a Location.
	if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.StatusCode != http.StatusNotModified {
		return nil, fmt.Errorf("%w: status %d", ErrRedirect, resp.StatusCode)
	}
	body, err := c.readBody(resp.Body)
	if err != nil {
		return nil, redact.Error(err)
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// readBody refuses a body over the cap rather than truncating it. The cap
// applies after decompression.
func (c *Client) readBody(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, c.cfg.BodyCap+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > c.cfg.BodyCap {
		return nil, ErrBodyTooLarge
	}
	return body, nil
}

// checkRedirect allows only a bodiless GET or HEAD to the same origin, so no
// credential or body is ever sent somewhere it was not addressed to (B50).
func (c *Client) checkRedirect(next *http.Request, via []*http.Request) error {
	first := via[0]
	safeMethod := first.Method == http.MethodGet || first.Method == http.MethodHead
	hasBody := first.Body != nil && first.Body != http.NoBody
	switch {
	case !c.cfg.Redirects.SameOrigin:
		return ErrRedirect
	case !safeMethod || hasBody:
		return fmt.Errorf("%w: the request is not safe to repeat", ErrRedirect)
	case len(via) > c.cfg.Redirects.MaxHops:
		return fmt.Errorf("%w: too many hops", ErrRedirect)
	case next.URL.Scheme != first.URL.Scheme || !strings.EqualFold(next.URL.Host, first.URL.Host):
		return fmt.Errorf("%w: it leaves the origin", ErrRedirect)
	}
	if err := netpolicy.CheckTarget(next.URL, c.cfg.Policy); err != nil {
		return fmt.Errorf("%w: %w", ErrRedirect, err)
	}
	next.Header.Del("Referer")
	return nil
}

// dial resolves once, checks every answer and connects to a checked literal, so
// the address checked is the address connected to (B2).
func (c *Client) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if !c.portAllowed(port) {
		return nil, fmt.Errorf("%w: %s", ErrPortRefused, port)
	}
	addrs, err := c.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	// One refused answer refuses the name: a mix of good and bad addresses is
	// what a rebinding attack looks like.
	for _, addr := range addrs {
		if err := c.cfg.Policy.Check(addr); err != nil {
			return nil, err
		}
	}
	var failures []error
	for _, addr := range addrs {
		dials.Add(1)
		conn, err := c.connect(ctx, network, net.JoinHostPort(addr.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		failures = append(failures, err)
	}
	return nil, errors.Join(failures...)
}

func (c *Client) portAllowed(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && (len(c.cfg.AllowedPorts) == 0 || slices.Contains(c.cfg.AllowedPorts, uint16(n)))
}

func (c *Client) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{addr}, nil
	}
	// The resolver's own error names internal DNS servers; leave it out.
	addrs, err := c.cfg.Resolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return nil, fmt.Errorf("%w %s", ErrResolve, host)
	}
	return addrs, nil
}

var dials atomic.Uint64

// Dials reports how many TCP connections the guarded transport has attempted
// in this process.
func Dials() uint64 { return dials.Load() }
