package outbound_test

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
)

// echo answers each message with itself.
func echo(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	for {
		kind, data, err := conn.Read(r.Context())
		if err != nil || conn.Write(r.Context(), kind, data) != nil {
			return
		}
	}
}

func roundTrip(t *testing.T, s *outbound.Socket, message string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := s.Write(ctx, []byte(message)); err != nil {
		return "", err
	}
	got, err := s.Read(ctx)
	return string(got), err
}

func (h *harness) dial(t *testing.T, id int64) (*outbound.Socket, error) {
	t.Helper()
	s, err := h.manager.Dial(t.Context(), id, outbound.Request{Path: "/socket"})
	if err == nil {
		t.Cleanup(func() { _ = s.Close() })
	}
	return s, err
}

func TestDial_SendsTheCredentialInAHeaderAndOutlivesTheTimeout(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, echo)
	h.add(t, 1, s.URL+"/base", `{"timeout_ms":200}`)

	socket, err := h.dial(t, 1)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	time.Sleep(300 * time.Millisecond) // the timeout is the handshake's, not the connection's
	got, err := roundTrip(t, socket, "hello")

	seen := rec.all()
	if err != nil || got != "hello" || len(seen) != 1 || seen[0].path != "/base/socket" ||
		!strings.Contains(seen[0].header.Get("Authorization"), `Token="`+apiKey+`"`) ||
		h.store.state(1).Outcome != upstream.OK {
		t.Errorf("%q %v %d requests, state %+v", got, err, len(seen), h.store.state(1))
	}
}

func TestDial_HandshakeFailuresAreClassified(t *testing.T) {
	cases := map[int]upstream.Outcome{
		http.StatusUnauthorized: upstream.CredentialRejected, http.StatusForbidden: upstream.CredentialRejected,
		http.StatusNotFound: upstream.NotFound, http.StatusServiceUnavailable: upstream.Unavailable,
		http.StatusOK: upstream.Invalid, http.StatusFound: upstream.Invalid,
	}
	for status, want := range cases {
		h := newHarness(t)
		s, _ := server(t, answers(status))
		h.add(t, 1, s.URL, "")
		_, err := h.dial(t, 1)
		if outbound.OutcomeOf(err) != want || h.store.state(1).Outcome != want {
			t.Errorf("%d: %v, state %q, want %q", status, err, h.store.state(1).Outcome, want)
		}
	}
}

func TestDial_PassesTheGatesOfEveryRequest(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, answers(http.StatusServiceUnavailable))
	h.add(t, 1, s.URL, `{"breaker_threshold":1}`)

	_, missing := h.dial(t, 2)
	_, first := h.dial(t, 1)
	_, open := h.dial(t, 1)

	expect(t, missing, upstream.NotConfigured)
	expect(t, first, upstream.Unavailable)
	expect(t, open, upstream.Unavailable)
	if len(rec.all()) != 1 {
		t.Errorf("%d requests, want 1: the breaker was open", len(rec.all()))
	}
}

func TestDial_ObeysAddressPolicyAndRedirects(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/", http.StatusFound)
	})
	h.add(t, 1, s.URL, "")
	h.add(t, 2, s.URL, "")
	public := h.store.records[2]
	public.AddressPolicy = netpolicy.Public
	h.store.records[2] = public

	_, redirected := h.dial(t, 1)
	_, refused := h.dial(t, 2)

	expect(t, redirected, upstream.Invalid)
	expect(t, refused, upstream.Refused)
	if len(rec.all()) != 1 {
		t.Errorf("%d requests, want 1", len(rec.all()))
	}
}

func TestDial_MessageOverTheCap(t *testing.T) {
	h := newHarness(t)
	s, _ := server(t, echo)
	h.add(t, 1, s.URL, `{"message_cap":8}`)
	socket, err := h.dial(t, 1)
	if err != nil {
		t.Fatal(err)
	}

	fits, err := roundTrip(t, socket, "12345678")
	_, tooLong := roundTrip(t, socket, "123456789")

	if fits != "12345678" || err != nil {
		t.Errorf("at the cap: %q %v", fits, err)
	}
	expect(t, tooLong, upstream.TooLarge)
}

func TestDial_OverTLSFromAServerThatAlsoSpeaksHTTP2(t *testing.T) {
	h := newHarness(t)
	s := httptest.NewUnstartedServer(http.HandlerFunc(echo))
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	bundle := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	h.add(t, 1, s.URL, `{"ca_bundle":`+strconv.Quote(string(bundle))+`}`)

	if _, err := h.manager.Do(t.Context(), 1, outbound.Request{Path: "/"}); err == nil {
		t.Log("an HTTP/2 connection is now pooled")
	}
	socket, err := h.dial(t, 1)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if got, err := roundTrip(t, socket, "hello"); err != nil || got != "hello" {
		t.Errorf("%q %v", got, err)
	}
}

func TestDial_AKindWithoutMessagesHasNoSocket(t *testing.T) {
	h := newHarness(t)
	s, rec := server(t, echo)
	h.add(t, 1, s.URL, "")
	record := h.store.records[1]
	record.Kind = "notify:webhook"
	h.store.records[1] = record

	_, err := h.dial(t, 1)

	expect(t, err, upstream.NotConfigured)
	if len(rec.all()) != 0 {
		t.Error("a request was sent")
	}
}
