package outbound_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/outbound"
)

func sameOrigin() outbound.Config {
	cfg := config()
	cfg.Redirects = outbound.Redirects{SameOrigin: true, MaxHops: 3}
	return cfg
}

// redirecting answers /start with status to location and everything else with ok.
func redirecting(status int, location string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/start" {
			ok(w, r)
			return
		}
		w.Header().Set("Location", location)
		w.WriteHeader(status)
	}
}

var credentials = http.Header{
	"Authorization": {"Bearer x"}, "Cookie": {"a=b"}, "X-Api-Key": {"k"}, "Referer": {"http://internal/"},
}

func TestRedirect_JellyfinUpstreamFollowsNone(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		s, rec := server(t, redirecting(status, "/next"))

		_, err := get(t, client(t, config()), s.URL+"/start")

		if !errors.Is(err, outbound.ErrRedirect) || len(rec.all()) != 1 {
			t.Errorf("%d: err = %v after %d requests", status, err, len(rec.all()))
		}
	}
}

func TestRedirect_WithoutLocationIsStillRefused(t *testing.T) {
	s, _ := server(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusFound) })

	if _, err := get(t, client(t, config()), s.URL); !errors.Is(err, outbound.ErrRedirect) {
		t.Errorf("err = %v", err)
	}
}

func TestRedirect_SameOriginIsFollowedWithoutReferer(t *testing.T) {
	s, rec := server(t, redirecting(http.StatusFound, "/next"))

	resp, err := do(t, client(t, sameOrigin()), http.MethodGet, s.URL+"/start", "", http.Header{"Authorization": {"Bearer x"}})

	hits := rec.all()
	if err != nil || string(resp.Body) != "ok" || len(hits) != 2 {
		t.Fatalf("Do = %v after %d requests", err, len(hits))
	}
	if hits[1].header.Get("Referer") != "" || hits[1].header.Get("Authorization") != "Bearer x" {
		t.Errorf("second request headers = %v", hits[1].header)
	}
}

// A different port is a different origin: nothing is sent there at all.
func TestRedirect_CrossHostDropsAuthorization(t *testing.T) {
	other, received := server(t, ok)
	for _, location := range []string{other.URL + "/", strings.Replace(other.URL, "127.0.0.1", "localhost", 1)} {
		s, _ := server(t, redirecting(http.StatusFound, location))

		_, err := do(t, client(t, sameOrigin()), http.MethodGet, s.URL+"/start", "", credentials)

		if !errors.Is(err, outbound.ErrRedirect) {
			t.Errorf("%s: err = %v", location, err)
		}
	}
	if hits := received.all(); len(hits) != 0 {
		t.Errorf("the other origin received %v", hits)
	}
}

func TestRedirect_307DoesNotReplayBody(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		s, rec := server(t, redirecting(status, "/next"))

		_, err := do(t, client(t, sameOrigin()), http.MethodPost, s.URL+"/start", "payload", nil)

		if !errors.Is(err, outbound.ErrRedirect) || len(rec.all()) != 1 {
			t.Errorf("%d: err = %v after %d requests", status, err, len(rec.all()))
		}
	}
}

func TestRedirect_HopCap(t *testing.T) {
	s, rec := server(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/again", http.StatusFound)
	})

	_, err := get(t, client(t, sameOrigin()), s.URL)

	if !errors.Is(err, outbound.ErrRedirect) || len(rec.all()) != 4 {
		t.Errorf("err = %v after %d requests, want 1 plus 3 hops", err, len(rec.all()))
	}
}

func TestRedirect_ToRefusedAddressIsRefused(t *testing.T) {
	// Another origin that is itself refused.
	s, _ := server(t, redirecting(http.StatusFound, "http://169.254.169.254/latest"))
	if _, err := get(t, client(t, sameOrigin()), s.URL+"/start"); !errors.Is(err, outbound.ErrRedirect) {
		t.Errorf("literal: err = %v", err)
	}

	// The same name, which now resolves to a refused address.
	closing, _ := server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		redirecting(http.StatusFound, "/next")(w, r)
	})
	cfg := sameOrigin()
	cfg.Resolver = &resolver{answers: [][]string{{"8.8.8.8"}, {"169.254.169.254"}}}
	c := client(t, cfg)
	dialled(c, closing.Listener.Addr().String())

	if _, err := get(t, c, "http://media.invalid/start"); !errors.Is(err, netpolicy.ErrAddressRefused) {
		t.Errorf("rebound name: err = %v", err)
	}
}

func TestRedirect_ToUserInformationIsRefused(t *testing.T) {
	s, rec := server(t, func(w http.ResponseWriter, r *http.Request) {
		redirecting(http.StatusFound, "http://u:p@"+r.Host+"/next")(w, r)
	})

	_, err := get(t, client(t, sameOrigin()), s.URL+"/start")

	if !errors.Is(err, outbound.ErrRedirect) || len(rec.all()) != 1 {
		t.Errorf("err = %v after %d requests", err, len(rec.all()))
	}
}
