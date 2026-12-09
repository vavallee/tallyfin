package inbound_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

func ok(w http.ResponseWriter, _ *http.Request) error {
	return inbound.WriteJSON(w, http.StatusOK, map[string]string{"ok": "yes"})
}

func get(path string, h inbound.Handler) inbound.Route {
	return inbound.Route{Method: http.MethodGet, Path: path, Handle: h, Data: authz.NoData}
}

func router(t *testing.T, cfg inbound.Config) *inbound.Router {
	t.Helper()
	if cfg.Routes == nil {
		cfg.Routes = []inbound.Route{
			get("/x", ok),
			{Method: http.MethodPost, Path: "/x", Data: authz.NoData, Handle: ok},
		}
	}
	if cfg.AllowedHosts == nil {
		cfg.AllowedHosts = []string{"stats.example"}
	}
	if cfg.Authenticate == nil { // tests of other stages run as an admin
		cfg.Authenticate = func(*http.Request) (authz.Principal, error) {
			return authz.Principal{AccountID: 1, Role: authz.Admin, Method: authz.Session}, nil
		}
	}
	if cfg.VerifyCSRF == nil { // tests of the CSRF stage refuse by header
		cfg.VerifyCSRF = func(req *http.Request) bool { return req.Header.Get("X-Test-No-Csrf") == "" }
	}
	r, err := inbound.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return r
}

type call struct {
	method, target, host, peer, body string
	header                           map[string]string
}

func serve(r http.Handler, c call) *httptest.ResponseRecorder {
	if c.method == "" {
		c.method = http.MethodGet
	}
	if c.target == "" {
		c.target = "/x"
	}
	var body io.Reader
	if c.body != "" {
		body = strings.NewReader(c.body)
	}
	req := httptest.NewRequestWithContext(context.Background(), c.method, c.target, body)
	req.Host = "stats.example"
	if c.host != "" {
		req.Host = c.host
	}
	if c.peer != "" {
		req.RemoteAddr = c.peer
	}
	for name, value := range c.header {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

type problemBody struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Detail    string `json:"detail"`
	Code      string `json:"code"`
	RequestID string `json:"requestId"`
}

func expectProblem(t *testing.T, w *httptest.ResponseRecorder, status int, code string) problemBody {
	t.Helper()
	var p problemBody
	err := json.Unmarshal(w.Body.Bytes(), &p)
	if err != nil || w.Code != status || p.Code != code || p.Status != status ||
		w.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("got %d %q %s, want a %d %s problem", w.Code, w.Header().Get("Content-Type"), w.Body, status, code)
	}
	if p.RequestID == "" || p.RequestID != w.Header().Get("X-Request-Id") {
		t.Errorf("request id %q, header %q", p.RequestID, w.Header().Get("X-Request-Id"))
	}
	return p
}

func TestMiddleware_OrderIsFixed(t *testing.T) {
	want := []string{
		"request_id", "observe", "forwarded", "host", "recover", "security_headers",
		"body_cap", "content_type", "setup", "address_limit", "authenticate", "authorize", "rate_limit", "csrf", "deadline", "audit",
	}

	got := router(t, inbound.Config{}).Stages()

	if !slices.Equal(got, want) {
		t.Errorf("stages = %v, want %v", got, want)
	}
}

func TestRequestID_KeptWhenWellFormedElseReplaced(t *testing.T) {
	r := router(t, inbound.Config{})
	for sent, kept := range map[string]bool{"abc-123_.X": true, "has space": false, strings.Repeat("a", 65): false, "": false} {
		got := serve(r, call{header: map[string]string{"X-Request-Id": sent}}).Header().Get("X-Request-Id")

		if got == "" || (got == sent) != kept {
			t.Errorf("sent %q, got %q", sent, got)
		}
	}
}

// seen is what a handler is given about the caller.
type seen struct {
	client inbound.Client
	header http.Header
}

func observe(t *testing.T, c call) seen {
	t.Helper()
	var got seen
	r := router(t, inbound.Config{
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		Routes: []inbound.Route{get("/x", func(w http.ResponseWriter, req *http.Request) error {
			got = seen{inbound.ClientFrom(req.Context()), req.Header.Clone()}
			return ok(w, req)
		})},
	})
	if w := serve(r, c); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return got
}

func forged() map[string]string {
	return map[string]string{
		"X-Forwarded-For": "203.0.113.9", "X-Forwarded-Proto": "https", "X-Forwarded-Host": "evil.example",
		"X-Real-Ip": "203.0.113.9", "Forwarded": "for=203.0.113.9",
		"Remote-User": "admin", "Remote-Groups": "admins",
	}
}

func TestForwarded_IgnoredFromUntrustedPeer(t *testing.T) {
	got := observe(t, call{peer: "198.51.100.7:4000", header: forged()})

	want := inbound.Client{Addr: netip.MustParseAddr("198.51.100.7"), Proto: "http", Relayed: true}
	if got.client != want {
		t.Errorf("client = %+v, want %+v", got.client, want)
	}
	for name := range forged() {
		if got.header.Get(name) != "" {
			t.Errorf("%s reached the handler", name)
		}
	}
}

func TestForwarded_FromTrustedPeer(t *testing.T) {
	cases := map[string]struct{ forwardedFor, proto, wantAddr, wantProto string }{
		"one hop":                     {"203.0.113.9", "https", "203.0.113.9", "https"},
		"client-supplied prefix":      {"192.0.2.1, 203.0.113.9", "", "203.0.113.9", "http"},
		"trusted proxies are skipped": {"203.0.113.9, 10.0.0.2", "", "203.0.113.9", "http"},
		"garbage keeps the peer":      {"nonsense", "gopher", "10.0.0.1", "http"},
		"no header":                   {"", "", "10.0.0.1", "http"},
	}
	for name, tc := range cases {
		got := observe(t, call{peer: "10.0.0.1:4000", header: map[string]string{
			"X-Forwarded-For": tc.forwardedFor, "X-Forwarded-Proto": tc.proto, "Remote-User": "ana",
		}})

		want := inbound.Client{Addr: netip.MustParseAddr(tc.wantAddr), Proto: tc.wantProto, ViaTrustedProxy: true}
		if got.client != want || got.header.Get("Remote-User") != "ana" {
			t.Errorf("%s: client = %+v, want %+v", name, got.client, want)
		}
	}
}

func TestHost_NotInAllowlistRefusedForSetupAndProxyModes(t *testing.T) {
	for _, mode := range []string{"setup", "proxy header"} { // both are credential-less
		r := router(t, inbound.Config{
			AllowedHosts:   []string{"Stats.Example", "::1"},
			CredentialLess: func(context.Context) bool { return true },
		})
		for _, host := range []string{"stats.example", "stats.example:8443", "STATS.EXAMPLE.", "[::1]:8080"} {
			if w := serve(r, call{host: host}); w.Code != http.StatusOK {
				t.Errorf("%s: Host %q refused: %d", mode, host, w.Code)
			}
		}
		for _, host := range []string{"rebound.example", "stats.example.evil.example", "192.0.2.4"} {
			expectProblem(t, serve(r, call{host: host}), http.StatusMisdirectedRequest, "host_not_allowed")
		}
	}
}

func TestHost_ForwardedHostFromTrustedProxyIsCheckedToo(t *testing.T) {
	r := router(t, inbound.Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}})

	w := serve(r, call{peer: "10.0.0.1:1", header: map[string]string{"X-Forwarded-Host": "rebound.example"}})

	expectProblem(t, w, http.StatusMisdirectedRequest, "host_not_allowed")
}

func TestHost_AnyAcceptedWhenCredentialsAreRequiredOrTheRouteSaysSo(t *testing.T) {
	signedIn := router(t, inbound.Config{CredentialLess: func(context.Context) bool { return false }})
	open := router(t, inbound.Config{Routes: []inbound.Route{
		{Method: http.MethodGet, Path: "/x", Data: authz.NoData, Handle: ok, AnyHost: true},
	}})

	for _, w := range []*httptest.ResponseRecorder{
		serve(signedIn, call{host: "other.example"}), serve(open, call{host: "other.example"}),
	} {
		if w.Code != http.StatusOK {
			t.Errorf("status %d: %s", w.Code, w.Body)
		}
	}
}

func failing(err error) inbound.Handler {
	return func(http.ResponseWriter, *http.Request) error { return err }
}

func TestProblem_NoInternalTextOnDatabaseError(t *testing.T) {
	var logged bytes.Buffer
	r := router(t, inbound.Config{
		Logger: slog.New(slog.NewTextHandler(&logged, nil)),
		Routes: []inbound.Route{get("/x", failing(errors.New(`ERROR: relation "account" does not exist (SQLSTATE 42P01)`)))},
	})

	w := serve(r, call{})

	p := expectProblem(t, w, http.StatusInternalServerError, "internal_error")
	if strings.Contains(w.Body.String(), "relation") || strings.Contains(w.Body.String(), "SQLSTATE") {
		t.Errorf("body = %s", w.Body)
	}
	if !strings.Contains(logged.String(), "SQLSTATE") || !strings.Contains(logged.String(), p.RequestID) {
		t.Errorf("log = %s", logged.String())
	}
}

func TestProblem_PanicBecomesProblemWithRequestID(t *testing.T) {
	var logged bytes.Buffer
	r := router(t, inbound.Config{
		Logger: slog.New(slog.NewTextHandler(&logged, nil)),
		Routes: []inbound.Route{get("/x", func(http.ResponseWriter, *http.Request) error { panic("secret internals") })},
	})

	w := serve(r, call{})

	p := expectProblem(t, w, http.StatusInternalServerError, "internal_error")
	if strings.Contains(w.Body.String(), "internals") || !strings.Contains(logged.String(), p.RequestID) {
		t.Errorf("body = %s, log = %s", w.Body, logged.String())
	}
}

func TestProblem_ReturnedByAHandlerIsSentAsIs(t *testing.T) {
	r := router(t, inbound.Config{Routes: []inbound.Route{
		get("/x", failing(&inbound.Problem{Status: http.StatusNotFound, Code: "not_found", Detail: "No such play."})),
	}})

	p := expectProblem(t, serve(r, call{}), http.StatusNotFound, "not_found")

	if p.Detail != "No such play." || p.Title != "Not Found" || p.Type != "about:blank" {
		t.Errorf("problem = %+v", p)
	}
}

func TestProblem_UnknownPathAndMethod(t *testing.T) {
	r := router(t, inbound.Config{})

	expectProblem(t, serve(r, call{target: "/nowhere"}), http.StatusNotFound, "not_found")
	expectProblem(t, serve(r, call{method: http.MethodDelete}), http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestCSP_HasNoUnsafeInline(t *testing.T) {
	r := router(t, inbound.Config{})
	for _, w := range []*httptest.ResponseRecorder{serve(r, call{}), serve(r, call{target: "/nowhere"})} {
		csp := w.Header().Get("Content-Security-Policy")

		if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") ||
			strings.Contains(csp, "unsafe-") {
			t.Errorf("Content-Security-Policy = %q", csp)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	plain := serve(router(t, inbound.Config{}), call{}).Header()
	secure := serve(router(t, inbound.Config{HSTS: true}), call{}).Header()

	for name, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "same-origin",
		"Cross-Origin-Opener-Policy": "same-origin", "Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control": "no-store",
	} {
		if got := plain.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if plain.Get("Permissions-Policy") == "" || plain.Get("Strict-Transport-Security") != "" ||
		secure.Get("Strict-Transport-Security") != "max-age=31536000" {
		t.Errorf("headers: %v / %v", plain, secure)
	}
}

func post(body, contentType string) call {
	c := call{method: http.MethodPost, body: body}
	if contentType != "" {
		c.header = map[string]string{"Content-Type": contentType}
	}
	return c
}

func TestBodyCap_DefaultAndPerRoute(t *testing.T) {
	r := router(t, inbound.Config{Routes: []inbound.Route{
		{Method: http.MethodPost, Path: "/x", Data: authz.NoData, Handle: ok},
		{Method: http.MethodPost, Path: "/small", Data: authz.NoData, Handle: ok, BodyCap: 4},
	}})
	tooBig := strings.Repeat("a", inbound.DefaultBodyCap+1)
	small := post("12345", "application/json")
	small.target = "/small"

	expectProblem(t, serve(r, post(tooBig, "application/json")), http.StatusRequestEntityTooLarge, "body_too_large")
	expectProblem(t, serve(r, small), http.StatusRequestEntityTooLarge, "body_too_large")
	if w := serve(r, post("{}", "application/json")); w.Code != http.StatusOK || inbound.DefaultBodyCap != 64<<10 {
		t.Errorf("status %d, cap %d", w.Code, inbound.DefaultBodyCap)
	}
}

func TestContentType_JSONRequiredForABody(t *testing.T) {
	r := router(t, inbound.Config{})
	for _, contentType := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data"} {
		w := serve(r, post("{}", contentType))

		expectProblem(t, w, http.StatusUnsupportedMediaType, "unsupported_media_type")
	}
	for _, c := range []call{post("{}", "application/json; charset=utf-8"), post("", ""), {}} {
		if w := serve(r, c); w.Code != http.StatusOK {
			t.Errorf("%+v: %d %s", c, w.Code, w.Body)
		}
	}
}

func TestDecodeJSON(t *testing.T) {
	r := router(t, inbound.Config{Routes: []inbound.Route{
		{Method: http.MethodPost, Path: "/x", Data: authz.NoData, BodyCap: 32, Handle: func(w http.ResponseWriter, req *http.Request) error {
			var in struct{ Name string }
			if err := inbound.DecodeJSON(req, &in); err != nil {
				return err
			}
			return inbound.WriteJSON(w, http.StatusOK, in)
		}},
	}})
	for body, want := range map[string]int{
		`{"Name":"a"}`: 200, `{"Other":1}`: 400, `{`: 400, `{} {}`: 400, "": 400,
	} {
		c := post(body, "application/json")
		if w := serve(r, c); w.Code != want {
			t.Errorf("%q: %d %s, want %d", body, w.Code, w.Body, want)
		}
	}

	// A body with no declared length is still capped.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x", io.MultiReader(strings.NewReader(`{"Name":"`+strings.Repeat("a", 64)+`"}`)))
	req.Host, req.ContentLength = "stats.example", -1
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	expectProblem(t, w, http.StatusRequestEntityTooLarge, "body_too_large")
}

func TestDeadline_ShorterThanTheWriteTimeout(t *testing.T) {
	var left time.Duration
	r := router(t, inbound.Config{Routes: []inbound.Route{get("/x", func(w http.ResponseWriter, req *http.Request) error {
		deadline, bounded := req.Context().Deadline()
		if bounded {
			left = time.Until(deadline)
		}
		return ok(w, req)
	})}})

	serve(r, call{})
	server := inbound.NewServer("127.0.0.1:0", r)

	if inbound.HandlerDeadline != 20*time.Second || left <= 19*time.Second || left > inbound.HandlerDeadline {
		t.Errorf("deadline %v, %v left", inbound.HandlerDeadline, left)
	}
	if server.WriteTimeout != 30*time.Second || server.ReadHeaderTimeout <= 0 || server.ReadTimeout <= 0 ||
		server.IdleTimeout <= 0 || server.MaxHeaderBytes <= 0 || server.Handler == nil {
		t.Errorf("server = %+v", server)
	}
}

func TestDeadline_ExpiryIsAProblem(t *testing.T) {
	r := router(t, inbound.Config{Deadline: time.Millisecond, Routes: []inbound.Route{
		get("/x", func(_ http.ResponseWriter, req *http.Request) error {
			<-req.Context().Done()
			return req.Context().Err()
		}),
	}})

	expectProblem(t, serve(r, call{}), http.StatusServiceUnavailable, "deadline_exceeded")
}

func TestAudit_HookRunsForDeclaredRoutesWithTheStatus(t *testing.T) {
	var events []inbound.AuditEvent
	r := router(t, inbound.Config{
		Audit: func(_ context.Context, e inbound.AuditEvent) { events = append(events, e) },
		Routes: []inbound.Route{
			get("/x", ok),
			{Method: http.MethodPost, Path: "/x", Data: authz.NoData, Audit: "thing.created", Handle: failing(
				&inbound.Problem{Status: http.StatusConflict, Code: "conflict"})},
		},
	})

	serve(r, call{})
	w := serve(r, call{method: http.MethodPost})

	if len(events) != 1 || events[0].Action != "thing.created" || events[0].Status != http.StatusConflict ||
		events[0].RequestID != w.Header().Get("X-Request-Id") || !events[0].Client.Addr.IsValid() {
		t.Errorf("events = %+v", events)
	}
}

func TestNew_RefusesARouteWithoutAHandlerOrDeclaredTwice(t *testing.T) {
	for name, routes := range map[string][]inbound.Route{
		"no handler": {{Method: http.MethodGet, Path: "/x"}},
		"twice":      {get("/x", ok), get("/x", ok)},
	} {
		if _, err := inbound.New(inbound.Config{Routes: routes}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The chain must find the same route the mux serves, or a route's audit action
// and body cap could be escaped by encoding the path.
func TestAudit_EscapedPathParameter(t *testing.T) {
	var actions []string
	r := router(t, inbound.Config{
		Audit:  func(_ context.Context, e inbound.AuditEvent) { actions = append(actions, e.Action) },
		Routes: []inbound.Route{{Method: http.MethodPost, Path: "/x/{id}", Data: authz.NoData, Handle: ok, Audit: "x.changed"}},
	})

	w := serve(r, call{method: http.MethodPost, target: "/x/a%2Fb"})

	if w.Code != http.StatusOK || !slices.Equal(actions, []string{"x.changed"}) {
		t.Errorf("status %d, actions %v", w.Code, actions)
	}
}

func TestProblem_NotAppendedToAStartedResponse(t *testing.T) {
	r := router(t, inbound.Config{Routes: []inbound.Route{get("/x", func(w http.ResponseWriter, _ *http.Request) error {
		_, _ = io.WriteString(w, "partial")
		return errors.New("then failed")
	})}})

	w := serve(r, call{})

	if w.Code != http.StatusOK || w.Body.String() != "partial" {
		t.Errorf("got %d %q", w.Code, w.Body)
	}
}

func TestStream_HasNoHandlerDeadlineAndFlushes(t *testing.T) {
	var bounded bool
	var flushErr error
	r := router(t, inbound.Config{Deadline: time.Millisecond, Routes: []inbound.Route{
		{Method: http.MethodGet, Path: "/events", Data: authz.NoData, Stream: true, Handle: func(w http.ResponseWriter, req *http.Request) error {
			_, bounded = req.Context().Deadline()
			time.Sleep(10 * time.Millisecond)
			flushErr = http.NewResponseController(w).Flush()
			_, err := w.Write([]byte("data: x\n\n"))
			return err
		}},
	}})

	w := serve(r, call{target: "/events"})

	if bounded || w.Code != http.StatusOK || flushErr != nil || w.Body.String() != "data: x\n\n" {
		t.Errorf("bounded %v, flush %v, %d %q", bounded, flushErr, w.Code, w.Body)
	}
}

func TestStream_OnlyAGetMayStream(t *testing.T) {
	_, err := inbound.New(inbound.Config{Routes: []inbound.Route{
		{Method: http.MethodPost, Path: "/events", Data: authz.NoData, Stream: true, Handle: ok},
	}})

	if err == nil {
		t.Error("a streaming POST was accepted")
	}
}

func appPage() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("the app")) })
}

func TestFallback_AnswersAGetNoRouteMatches(t *testing.T) {
	r := router(t, inbound.Config{Fallback: appPage()})

	for _, c := range []call{{target: "/"}, {target: "/activity"}, {target: "/assets/a.js"}, {method: http.MethodHead, target: "/"}} {
		w := serve(r, c)
		if w.Code != http.StatusOK || w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s %s: %d %v", c.method, c.target, w.Code, w.Header())
		}
	}
}

// An unknown API path is not the app's page, and nothing but reading reaches it.
func TestFallback_NeverAnswersTheAPIOrAChange(t *testing.T) {
	r := router(t, inbound.Config{Fallback: appPage()})

	for _, c := range []call{{target: "/api"}, {target: "/api/"}, {target: "/api/v1/nothing"}, {method: http.MethodPost, target: "/activity"},
		{method: http.MethodDelete, target: "/"}} {
		expectProblem(t, serve(r, c), http.StatusNotFound, "not_found")
	}
	if w := serve(r, call{target: "/", host: "evil.example"}); w.Code == http.StatusOK {
		t.Errorf("a host that is not allowed was answered: %d", w.Code)
	}
}
