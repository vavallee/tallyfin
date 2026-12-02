package outbound_test

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/outbound"
)

// resolver answers each lookup with the next entry, repeating the last.
type resolver struct {
	mu      sync.Mutex
	answers [][]string
	lookups int
}

func (r *resolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.answers) == 0 {
		return nil, errors.New("no such host: resolver detail 10.0.0.53")
	}
	answer := r.answers[min(r.lookups, len(r.answers)-1)]
	r.lookups++
	var addrs []netip.Addr
	for _, a := range answer {
		addrs = append(addrs, netip.MustParseAddr(a))
	}
	return addrs, nil
}

func config() outbound.Config {
	return outbound.Config{Policy: netpolicy.OperatorService, Timeout: 5 * time.Second, BodyCap: 1 << 10}
}

func client(t *testing.T, cfg outbound.Config) *outbound.Client {
	t.Helper()
	c, err := outbound.NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

type hit struct {
	method, path, body string
	header             http.Header
}

type recorder struct {
	mu   sync.Mutex
	hits []hit
}

func (r *recorder) all() []hit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hit(nil), r.hits...)
}

// server records every request and then lets handle answer it.
func server(t *testing.T, handle http.HandlerFunc) (*httptest.Server, *recorder) {
	t.Helper()
	rec := &recorder{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.hits = append(rec.hits, hit{r.Method, r.URL.Path, string(body), r.Header.Clone()})
		rec.mu.Unlock()
		handle(w, r)
	}))
	t.Cleanup(s.Close)
	return s, rec
}

func ok(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }

func do(t *testing.T, c *outbound.Client, method, target, body string, header http.Header) (*outbound.Response, error) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, target, reader)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	return c.Do(req)
}

func get(t *testing.T, c *outbound.Client, target string) (*outbound.Response, error) {
	t.Helper()
	return do(t, c, http.MethodGet, target, "", nil)
}

func TestClient_ReturnsStatusHeaderAndBody(t *testing.T) {
	s, _ := server(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-A", "b")
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "body")
	})

	resp, err := get(t, client(t, config()), s.URL)

	if err != nil || resp.Status != http.StatusTeapot || resp.Header.Get("X-A") != "b" || string(resp.Body) != "body" {
		t.Errorf("Do = %+v, %v", resp, err)
	}
}

func TestBody_OverCapIsTooLargeNotTruncated(t *testing.T) {
	s, _ := server(t, func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		_, _ = io.WriteString(w, strings.Repeat("a", n))
	})
	c := client(t, config())

	exact, exactErr := get(t, c, s.URL+"?n=1024")
	over, overErr := get(t, c, s.URL+"?n=1025")

	if exactErr != nil || len(exact.Body) != 1024 {
		t.Errorf("a body at the cap: %v", exactErr)
	}
	if !errors.Is(overErr, outbound.ErrBodyTooLarge) || over != nil {
		t.Errorf("over the cap = %v, %v; want ErrBodyTooLarge and no response", over, overErr)
	}
}

func TestClient_Timeout(t *testing.T) {
	release := make(chan struct{})
	s, _ := server(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) }) // runs before the server closes
	cfg := config()
	cfg.Timeout = 50 * time.Millisecond

	_, err := get(t, client(t, cfg), s.URL)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want a deadline", err)
	}
}

// dialled replaces the network connect and records each address it is given.
func dialled(c *outbound.Client, target string) *[]string {
	var mu sync.Mutex
	addresses := &[]string{}
	outbound.SetConnect(c, func(ctx context.Context, network, address string) (net.Conn, error) {
		mu.Lock()
		*addresses = append(*addresses, address)
		mu.Unlock()
		return (&net.Dialer{}).DialContext(ctx, network, target)
	})
	return addresses
}

func TestDial_ConnectsToTheCheckedLiteral(t *testing.T) {
	s, _ := server(t, ok)
	cfg := config()
	cfg.Policy, cfg.Resolver = netpolicy.Public, &resolver{answers: [][]string{{"8.8.8.8"}}}
	c := client(t, cfg)
	addresses := dialled(c, s.Listener.Addr().String())

	_, err := get(t, c, "http://media.invalid:8096/")

	if err != nil || len(*addresses) != 1 || (*addresses)[0] != "8.8.8.8:8096" {
		t.Errorf("dialled %v, %v; want the literal 8.8.8.8:8096", *addresses, err)
	}
}

func TestDial_RebindingResolverIsRefusedAtConnect(t *testing.T) {
	s, rec := server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close") // the next request dials again
		ok(w, r)
	})
	cfg := config()
	cfg.Resolver = &resolver{answers: [][]string{{"8.8.8.8"}, {"169.254.169.254"}}}
	c := client(t, cfg)
	addresses := dialled(c, s.Listener.Addr().String())

	_, firstErr := get(t, c, "http://media.invalid/")
	_, secondErr := get(t, c, "http://media.invalid/")

	if firstErr != nil || !errors.Is(secondErr, netpolicy.ErrAddressRefused) {
		t.Errorf("first %v, second %v; want success then refused", firstErr, secondErr)
	}
	if len(*addresses) != 1 || len(rec.all()) != 1 {
		t.Errorf("dialled %v: the refused address was connected to", *addresses)
	}
}

func TestDial_OneRefusedAnswerRefusesTheName(t *testing.T) {
	cfg := config()
	cfg.Resolver = &resolver{answers: [][]string{{"8.8.8.8", "169.254.169.254"}}}
	c := client(t, cfg)
	addresses := dialled(c, "127.0.0.1:1")

	_, err := get(t, c, "http://media.invalid/")

	if !errors.Is(err, netpolicy.ErrAddressRefused) || len(*addresses) != 0 {
		t.Errorf("err = %v, dialled %v", err, *addresses)
	}
}

func TestDial_ResolveFailureHidesResolverDetail(t *testing.T) {
	cfg := config()
	cfg.Resolver = &resolver{}

	_, err := get(t, client(t, cfg), "http://media.invalid/")

	if !errors.Is(err, outbound.ErrResolve) || strings.Contains(err.Error(), "10.0.0.53") {
		t.Errorf("err = %v", err)
	}
}

func TestDial_PortNotAllowed(t *testing.T) {
	s, rec := server(t, ok)
	cfg := config()
	cfg.AllowedPorts = []uint16{80, 443}

	_, err := get(t, client(t, cfg), s.URL)

	if !errors.Is(err, outbound.ErrPortRefused) || len(rec.all()) != 0 {
		t.Errorf("err = %v", err)
	}
}

func TestClient_PublicPolicyRefusesLoopback(t *testing.T) {
	s, rec := server(t, ok)
	cfg := config()
	cfg.Policy = netpolicy.Public

	_, err := get(t, client(t, cfg), s.URL)

	if !errors.Is(err, netpolicy.ErrAddressRefused) || len(rec.all()) != 0 {
		t.Errorf("err = %v", err)
	}
}

func TestClient_IgnoresProxyEnvironment(t *testing.T) {
	proxy, proxied := server(t, ok)
	s, _ := server(t, ok)
	t.Setenv("HTTP_PROXY", proxy.URL)
	cfg := config()
	cfg.Resolver = &resolver{answers: [][]string{{"8.8.8.8"}}}
	c := client(t, cfg)
	dialled(c, s.Listener.Addr().String())

	_, err := get(t, c, "http://media.invalid/")

	if err != nil || len(proxied.all()) != 0 {
		t.Errorf("err = %v, proxy saw %d requests", err, len(proxied.all()))
	}
}

func TestClient_RefusesBadRequestURLs(t *testing.T) {
	for _, target := range []string{"ftp://example.org/", "http://user:pw@127.0.0.1/"} {
		if _, err := get(t, client(t, config()), target); err == nil {
			t.Errorf("%s was sent", target)
		}
	}
}

func TestClient_ErrorsCarryNoSecretFromTheURL(t *testing.T) {
	_, err := get(t, client(t, config()), "http://127.0.0.1:1/?api_key=c4n4ry")

	if err == nil || strings.Contains(err.Error(), "c4n4ry") {
		t.Errorf("err = %v", err)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && strings.Contains(urlErr.URL, "c4n4ry") {
		t.Errorf("url.Error.URL = %s", urlErr.URL)
	}
}

func TestNewClient_RefusesUnsafeOrIncompleteConfig(t *testing.T) {
	for name, change := range map[string]func(*outbound.Config){
		"no policy":          func(c *outbound.Config) { c.Policy = "" },
		"unknown policy":     func(c *outbound.Config) { c.Policy = "any" },
		"no timeout":         func(c *outbound.Config) { c.Timeout = 0 },
		"no body cap":        func(c *outbound.Config) { c.BodyCap = 0 },
		"empty CA bundle":    func(c *outbound.Config) { c.CABundle = []byte("not PEM") },
		"hops without a cap": func(c *outbound.Config) { c.Redirects = outbound.Redirects{SameOrigin: true} },
	} {
		cfg := config()
		change(&cfg)
		if _, err := outbound.NewClient(cfg); err == nil {
			t.Errorf("%s: NewClient succeeded", name)
		}
	}
}

func tlsServer(t *testing.T, maxVersion uint16) (*httptest.Server, []byte) {
	t.Helper()
	s := httptest.NewUnstartedServer(http.HandlerFunc(ok))
	s.TLS = &tls.Config{MaxVersion: maxVersion} //nolint:gosec // G402: an old server is the case under test
	s.StartTLS()
	t.Cleanup(s.Close)
	return s, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
}

func TestTLS_VerifiesAgainstSystemRootsPlusBundle(t *testing.T) {
	s, bundle := tlsServer(t, 0)
	trusted := config()
	trusted.CABundle = bundle

	_, unknown := get(t, client(t, config()), s.URL)
	_, known := get(t, client(t, trusted), s.URL)

	var certErr *tls.CertificateVerificationError
	if unknown == nil || !strings.Contains(unknown.Error(), "certificate") {
		t.Errorf("unknown authority: %v (%v)", unknown, errors.As(unknown, &certErr))
	}
	if known != nil {
		t.Errorf("with the bundle: %v", known)
	}
}

func TestTLS_RefusesBelow12(t *testing.T) {
	s, bundle := tlsServer(t, tls.VersionTLS11)
	cfg := config()
	cfg.CABundle = bundle

	if _, err := get(t, client(t, cfg), s.URL); err == nil {
		t.Error("a TLS 1.1 server was accepted")
	}
}
