package inbound_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

// Handlers read path parameters from the standard library's request, because
// only this package may import the router underneath.
func TestRouter_HandlersReadPathParameters(t *testing.T) {
	var got string
	router, err := inbound.New(inbound.Config{Routes: []inbound.Route{{
		Method: http.MethodGet, Path: "/healthz", AnyHost: true,
		Handle: func(http.ResponseWriter, *http.Request) error { return nil },
	}, {
		Method: http.MethodGet, Path: "/readyz", AnyHost: true,
		Handle: func(http.ResponseWriter, *http.Request) error { return nil },
	}, {
		Method: http.MethodGet, Path: "/api/v1/setup", AnyHost: true,
		Handle: func(http.ResponseWriter, *http.Request) error { return nil },
	}, {
		Method: http.MethodGet, Path: "/things/{id}/parts/{part}", AnyHost: true, Data: "none",
		Handle: func(_ http.ResponseWriter, r *http.Request) error {
			got = r.PathValue("id") + " " + r.PathValue("part")
			return nil
		},
	}}, Authenticate: asAdmin})
	if err != nil {
		t.Fatal(err)
	}

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/things/12/parts/b", nil))

	if got != "12 b" {
		t.Errorf("parameters = %q", got)
	}
}

func asAdmin(*http.Request) (authz.Principal, error) {
	return authz.Principal{AccountID: 1, Role: authz.Admin, Method: authz.Session}, nil
}
