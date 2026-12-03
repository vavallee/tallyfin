package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestServe_MetricsForAListedNetworkAndMaskedUsernames(t *testing.T) {
	vars := serveEnv(t, schemaURL(t))
	vars["TALLYFIN_METRICS_ALLOWED_NETWORKS"] = "127.0.0.0/8"
	vars["TALLYFIN_LOG_MASK_USERNAMES"] = "true"
	vars["TALLYFIN_LOG_LEVEL"] = "debug"
	s := startServe(t, vars)
	c := &client{t: t, base: "http://" + s.addr}
	c.call(http.MethodPost, "/api/v1/setup",
		map[string]string{"setupToken": setupToken(t, s.console.String()), "username": "maskedperson", "password": ownerPassword})
	c.call(http.MethodPost, "/api/v1/auth/sign-in", map[string]string{"username": "maskedperson", "password": ownerPassword})

	code, body := fetch(t, "http://"+s.addr+"/metrics")
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"tallyfin_build_info{", "go_goroutines", "process_", `route="/api/v1/auth/sign-in"`} {
		if !strings.Contains(body, want) {
			t.Errorf("%d: no %s in\n%.2000s", code, want, body)
		}
	}
	log := s.log.String()
	if !strings.Contains(log, `"msg":"signed in"`) || !strings.Contains(log, `"msg":"request"`) || strings.Contains(log, "maskedperson") {
		t.Errorf("log:\n%s", log)
	}
}
