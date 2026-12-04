//go:build integration

package jellyfinit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
)

const container = "tallyfin-it-jellyfin"

// docker runs one docker command on the disposable server's container.
func docker(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", args...).CombinedOutput() //nolint:gosec // G702: the test's own arguments
	if err != nil {
		t.Fatalf("docker %v: %v: %s", args, err, out)
	}
}

// replace puts another image on the server's data.
func replace(t *testing.T, image, volumes string) {
	t.Helper()
	u, err := url.Parse(shared.base)
	if err != nil {
		t.Fatal(err)
	}
	docker(t, "stop", container)
	docker(t, "rm", container)
	docker(t, "create", "--name", container, "-p", "127.0.0.1:"+u.Port()+":8096",
		"-v", volumes+"-config:/config", "-v", volumes+"-media:/media", image)
	docker(t, "start", container)
}

// starting keeps each different answer of a server that is not ready yet.
type starting struct {
	behaviour
	seen map[string]bool
}

func (s starting) once(name string, status int, body []byte) {
	s.t.Helper()
	// A startup page differs on every request, by the log lines in it.
	key := fmt.Sprintf("%s %d %v %v", name, status, json.Valid(body), len(body) == 0)
	if !s.seen[key] {
		s.seen[key] = true
		s.keep(name, status, body)
	}
}

// ask keeps what a path answers now, and returns the status; 0 when nothing
// answers.
func (s starting) ask(name, path, auth string) (int, []byte) {
	s.t.Helper()
	resp, err := shared.send(s.t.Context(), http.MethodGet, path, auth, nil)
	if err != nil {
		return 0, nil
	}
	return resp.Status, bytes.Clone(resp.Body)
}

// socket keeps whether a websocket is accepted now.
func (s starting) socket(manager *outbound.Manager) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 2*time.Second)
	defer cancel()
	socket, err := manager.Dial(ctx, 1, outbound.Request{Path: "/socket"})
	var failure *outbound.Error
	switch {
	case err == nil:
		s.once("GET socket starting", http.StatusSwitchingProtocols, []byte(`{}`))
		_ = socket.Close()
	case errors.As(err, &failure) && failure.Status != 0:
		s.once("GET socket starting", failure.Status, []byte(`{}`))
	}
}

// V12: what a server answers while another version starts on its data. Run
// alone, by scripts/ci/jellyfin-upgrade.sh: it replaces the server.
func TestIntegration_V12_UpgradeIsReportedAsStarting(t *testing.T) {
	image, volumes := os.Getenv("TALLYFIN_IT_UPGRADE_TO"), os.Getenv("TALLYFIN_IT_VOLUMES")
	if image == "" || volumes == "" {
		t.Skip("run by scripts/ci/jellyfin-upgrade.sh")
	}
	manager := shared.manager(t, shared.apiKey)
	c := jellyfin.New(manager, 1)
	before, err := c.TestConnection(within(t, 10*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	replace(t, image, volumes)
	// The fixtures belong to the version being started, which the server cannot
	// say yet.
	b := starting{behaviour: recordAs(t, os.Getenv("TALLYFIN_IT_UPGRADE_VERSION"), "v12"), seen: map[string]bool{}}
	ready, outcomes := b.watch(t, c, manager)

	if ready.Version == before.Version {
		t.Errorf("still %s", ready.Version)
	}
	if !slices.Contains(outcomes, upstream.ServerUpgrading) {
		t.Errorf("never reported as upgrading: %v", outcomes)
	}
	for _, o := range outcomes {
		// Nothing answering at all is the other thing a restart looks like.
		if o != upstream.ServerUpgrading && o != upstream.Unavailable {
			t.Errorf("reported as %q while starting", o)
		}
	}
}

// watch tests the connection until it succeeds.
func (s starting) watch(t *testing.T, c *jellyfin.Client, manager *outbound.Manager) (jellyfin.SystemInfo, []upstream.Outcome) {
	t.Helper()
	var outcomes []upstream.Outcome
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		publicStatus, public := s.ask("public", "/System/Info/Public", "")
		infoStatus, info := s.ask("info", "/System/Info", shared.keyAuth())
		found, err := c.TestConnection(within(t, 5*time.Second))
		if err == nil {
			_, ready := s.ask("public", "/System/Info/Public", "")
			s.keep("GET System Info Public ready", http.StatusOK, ready)
			return found, outcomes
		}
		outcomes = append(outcomes, outbound.OutcomeOf(err))
		if infoStatus != http.StatusOK {
			if publicStatus != 0 {
				s.once("GET System Info Public starting", publicStatus, public)
			}
			if infoStatus != 0 {
				s.once("GET System Info starting", infoStatus, info)
				s.socket(manager)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("not ready in time: %v", outcomes)
	return jellyfin.SystemInfo{}, nil
}
