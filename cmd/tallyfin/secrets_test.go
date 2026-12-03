package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/redact"
	"github.com/vavallee/tallyfin/internal/store"
)

const canarySecret = "c4n4ry-jellyfin-api-key" // gitleaks:allow (a made-up test value)

func material(fill byte) []byte { return bytes.Repeat([]byte{fill, fill + 1}, 16) }

func keyringValue(ids ...string) string {
	entries := make([]string, len(ids))
	for i, id := range ids {
		entries[i] = id + ":" + base64.StdEncoding.EncodeToString(material(id[1]))
	}
	return strings.Join(entries, ",")
}

// seedCredential stores the canary sealed under k1.
func seedCredential(t *testing.T, databaseURL string) {
	t.Helper()
	ring, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: material('1')})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := ring.Seal([]byte(canarySecret), secretbox.Binding{Type: "jellyfin_api_key", OwnerID: 1})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(context.Background(), `with c as (
			insert into credential (type, key_id, ciphertext) values ('jellyfin_api_key', $1, $2) returning id)
		insert into upstream (id, kind, base_url, credential_id)
		overriding system value select 1, 'jellyfin', 'http://jellyfin.invalid', id from c`,
		sealed.KeyID, sealed.Ciphertext)
	if err != nil {
		t.Fatal(err)
	}
}

// callRefusingUpstream sends the seeded credential through the API manager to a
// server that echoes it back in a refusal.
func callRefusingUpstream(t *testing.T, databaseURL string, log *slog.Logger, record func(string, error)) {
	t.Helper()
	sent := make(chan string, 8)
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent <- r.Header.Get("Authorization")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(r.Header.Get("Authorization"))) //nolint:gosec // G705: a test server
	}))
	t.Cleanup(echo.Close)

	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	upstreams := store.NewUpstreams(pool)
	base, err := netpolicy.ParseURL(echo.URL, netpolicy.OperatorService)
	if err != nil {
		t.Fatal(err)
	}
	if err := upstreams.SetURL(context.Background(), 1, base); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `update upstream set address_policy = 'operator-service'`); err != nil {
		t.Fatal(err)
	}
	ring, ringErr := secretbox.NewRing(secretbox.Key{ID: "k1", Material: material('1')},
		secretbox.Key{ID: "k2", Material: material('2')})
	macs, macErr := mac.NewRing(material('s'))
	manager, managerErr := outbound.NewManager(outbound.ManagerConfig{
		Registry: upstreams, States: upstreams, Secrets: ring, MACs: macs, Logger: log,
	})
	if err := errors.Join(ringErr, macErr, managerErr); err != nil {
		t.Fatal(err)
	}

	_, doErr := manager.Do(context.Background(), 1, outbound.Request{Path: "/x"})
	_, probeErr := manager.Probe(context.Background(), 1, outbound.Request{Path: "/x"})

	record("", doErr)
	record("", probeErr)
	var failure *outbound.Error
	if errors.As(probeErr, &failure) {
		record(failure.Detail, nil)
	}
	if len(sent) != 2 || !strings.Contains(<-sent, canarySecret) {
		t.Fatalf("the credential was not sent twice: %v, %v", doErr, probeErr)
	}
}

// serveAndSendCanary sends the canary where a client might wrongly put a
// credential and keeps what the server logged and answered.
func serveAndSendCanary(t *testing.T, databaseURL string, record func(string, error)) {
	t.Helper()
	s := startServe(t, serveEnv(t, databaseURL))
	for _, path := range []string{"/api/v1/system/info?apikey=", "/nowhere?token=", "/readyz?key="} {
		_, body := fetch(t, "http://"+s.addr+path+canarySecret)
		record(body, nil)
	}
	err := s.stop()
	record(s.log.String(), err)
}

func runRekey(t *testing.T, databaseURL, keyring string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(context.Background(), []string{"rekey"}, env(map[string]string{
		"TALLYFIN_DATABASE_URL": databaseURL,
		"TALLYFIN_KEYRING":      keyring,
	}), streams{out: &out})
	return out.String(), err
}

func TestRekeyCommand(t *testing.T) {
	databaseURL := schemaURL(t)
	if _, err := command(t, databaseURL, "migrate"); err != nil {
		t.Fatal(err)
	}
	seedCredential(t, databaseURL)

	out, err := runRekey(t, databaseURL, keyringValue("k2", "k1"))

	if err != nil || out != "re-encrypted 1 of 1 credentials under key k2\n" {
		t.Errorf("rekey = %q, %v", out, err)
	}
}

func TestRekeyNeedsAKeyring(t *testing.T) {
	_, err := runRekey(t, "postgres://u@127.0.0.1:1/db", "")

	if err == nil || !strings.Contains(err.Error(), "TALLYFIN_KEYRING is required") {
		t.Errorf("err = %v", err)
	}
}

// This test grows with every milestone: each new surface that handles a
// credential adds its output here (THREAT_MODEL.md C1).
func TestCanary_CredentialNeverInLogsOrResponses(t *testing.T) {
	databaseURL := schemaURL(t)
	var seen bytes.Buffer
	log := redact.NewLogger(&seen, slog.LevelDebug)
	record := func(out string, err error) {
		seen.WriteString(out)
		if err != nil {
			seen.WriteString(describe(err))
			log.Error("command failed", "error", err)
		}
	}

	record(command(t, databaseURL, "migrate"))
	seedCredential(t, databaseURL)
	record(runRekey(t, databaseURL, keyringValue("k2", "k1")))
	record(runRekey(t, databaseURL, keyringValue("k3"))) // cannot decrypt
	record(command(t, databaseURL, "db-check"))
	record(command(t, "postgres://u:"+canarySecret+"@127.0.0.1:1/db", "migrate"))
	record(runRekey(t, databaseURL, "k1:"+canarySecret)) // malformed key
	record(command(t, databaseURL, canarySecret))        // unknown command
	callRefusingUpstream(t, databaseURL, log, record)
	record("", run(context.Background(), []string{"serve"},
		env(serveEnv(t, "postgres://u:"+canarySecret+"@127.0.0.1:1/db")), streams{out: &seen, console: &seen}))
	serveAndSendCanary(t, databaseURL, record)

	var stored string
	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	err = pool.QueryRow(context.Background(), `select encode(ciphertext, 'escape') from credential`).Scan(&stored)
	if err != nil {
		t.Fatal(err)
	}
	seen.WriteString(stored)

	if strings.Contains(seen.String(), canarySecret) {
		t.Errorf("the canary appears:\n%s", seen.String())
	}
	if !strings.Contains(seen.String(), "command failed") {
		t.Error("no failure was logged; the test exercised nothing")
	}
}

func TestDescribeRedactsErrorText(t *testing.T) {
	err := store.ErrPending
	if got := describe(err); !strings.Contains(got, err.Error()) {
		t.Errorf("describe = %q", got)
	}
	if got := describe(errString("password=" + canarySecret)); strings.Contains(got, canarySecret) {
		t.Errorf("describe = %q", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
