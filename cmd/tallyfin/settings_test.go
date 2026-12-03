package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestServe_ServesSettings(t *testing.T) {
	s := startServe(t, serveEnv(t, schemaURL(t)))
	c := &client{t: t, base: "http://" + s.addr}
	c.call(http.MethodPost, "/api/v1/setup",
		map[string]string{"setupToken": setupToken(t, s.console.String()), "username": "owner", "password": ownerPassword})
	c.call(http.MethodPost, "/api/v1/auth/sign-in", map[string]string{"username": "owner", "password": ownerPassword})

	_, body := c.call(http.MethodGet, "/api/v1/settings", nil)
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(body, `"items":[`) {
		t.Errorf("settings = %s", body)
	}
}
