package jellyfin_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
)

// The register of docs/ROADMAP.md section 3.3: which behaviours have fixtures
// from which versions.
func TestVerification_OneFixturePerBehaviourAndVersion(t *testing.T) {
	supported := []string{"10.11.11", "12.0.0", "12.4.0"}
	register := map[string][]string{
		"v1": supported, "v3": supported, "v4": supported, "v5": supported, "v6": supported, "v10": supported,
		"v12": {"12.0.0", "12.4.0"}, // upgraded from 10.11.11
		// The web client, driven by test/integration/jellyfin.
		"v2": {"10.11.11", "12.4.0"}, "v7": supported, "v9": {"12.4.0"},
	}
	for id, versions := range register {
		for _, version := range versions {
			found, err := filepath.Glob(filepath.Join(recordings, version, id, "*.json"))
			if err != nil || len(found) == 0 {
				t.Errorf("%s has no fixture from %s", id, version)
			}
		}
	}
}

// answered is a recorded answer and the status in its file name.
type answered struct {
	status int
	body   []byte
}

func answers(t *testing.T, version, stem string) []answered {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(recordings, version, "v12", stem+".*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var found []answered
	for _, file := range files {
		status, err := strconv.Atoi(strings.Split(filepath.Base(file), ".")[1])
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		body, err := os.ReadFile(file) // #nosec G304 -- committed fixtures
		if err != nil {
			t.Fatal(err)
		}
		// The recorder notes that a body was not JSON instead of keeping it.
		var note struct{ NotJSON bool }
		if json.Unmarshal(body, &note) == nil && note.NotJSON {
			body = []byte("<html>starting</html>")
		}
		found = append(found, answered{status, body})
	}
	return found
}

func serving(t *testing.T, a answered) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(a.status)
		_, _ = w.Write(a.body)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestUpgrade_StartupPageClassifiedServerUpgrading(t *testing.T) {
	for _, version := range []string{"12.0.0", "12.4.0"} {
		starting := answers(t, version, "get-system-info-public-starting")
		var statuses []int
		for _, a := range starting {
			c, _ := clientOf(t, serving(t, a), "")

			_, err := c.PublicInfo(within(t))

			statuses = append(statuses, a.status)
			if got := outbound.OutcomeOf(err); got != upstream.ServerUpgrading {
				t.Errorf("%s, status %d %.80s: %q (%v)", version, a.status, a.body, got, err)
			}
		}
		// Both a startup page and the answer that looks like a server's own.
		if !slices.Contains(statuses, http.StatusServiceUnavailable) || !slices.Contains(statuses, http.StatusOK) {
			t.Errorf("%s: starting answers recorded with statuses %v", version, statuses)
		}
		for _, a := range answers(t, version, "get-system-info-public-ready") {
			c, _ := clientOf(t, serving(t, a), "")

			info, err := c.PublicInfo(within(t))

			if err != nil || info.Version != version {
				t.Errorf("%s ready: %+v %v", version, info, err)
			}
		}
	}
}
