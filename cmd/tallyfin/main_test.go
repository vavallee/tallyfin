package main

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func env(pairs map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := pairs[name]
		return v, ok
	}
}

func command(t *testing.T, databaseURL string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(context.Background(), args, env(map[string]string{"TALLYFIN_DATABASE_URL": databaseURL}), streams{out: &out})
	return out.String(), err
}

// schemaURL is a database URL whose connections use a fresh, empty schema.
func schemaURL(t *testing.T) string {
	t.Helper()
	schema := testdb.NewSchema(t)
	u, err := url.Parse(testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("search_path", schema.Name)
	u.RawQuery = query.Encode()
	return u.String()
}

func TestRunPrintsTheBuildOnOneLine(t *testing.T) {
	out, err := command(t, "")

	if err != nil || out != "tallyfin dev\n" {
		t.Errorf("run() = %q, %v", out, err)
	}
}

func TestRunReturnsTheWriteError(t *testing.T) {
	if err := run(context.Background(), nil, env(nil), streams{out: failingWriter{}}); err == nil {
		t.Error("run() error = nil, want the writer's error")
	}
}

func TestRunRefusesUnknownCommandsAndExtraArguments(t *testing.T) {
	for _, args := range [][]string{{"serv"}, {"migrate", "--force"}} {
		if _, err := command(t, "", args...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
}

func TestDatabaseCommandsNeedTheURL(t *testing.T) {
	for _, name := range []string{"migrate", "db-check"} {
		if _, err := command(t, "", name); err == nil || !strings.Contains(err.Error(), "TALLYFIN_DATABASE_URL is required") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestMigrateThenDBCheck(t *testing.T) {
	databaseURL := schemaURL(t)

	before, beforeErr := command(t, databaseURL, "db-check")
	applied, applyErr := command(t, databaseURL, "migrate")
	again, againErr := command(t, databaseURL, "migrate")
	after, afterErr := command(t, databaseURL, "db-check")

	if !errors.Is(beforeErr, store.ErrPending) || !strings.Contains(before, "pending: 001_schema.sql, 002_credential_owner.sql, 003_upstream_state.sql, 004_sign_in.sql, 005_token_name.sql, 006_audit_retention.sql, 007_secret_setting.sql, 008_server_details.sql, 009_library_deleted.sql, 010_ingest.sql, 011_catalogue.sql") {
		t.Errorf("db-check before = %q, %v", before, beforeErr)
	}
	if applyErr != nil || applied != "applied 001_schema.sql\napplied 002_credential_owner.sql\napplied 003_upstream_state.sql\napplied 004_sign_in.sql\napplied 005_token_name.sql\napplied 006_audit_retention.sql\napplied 007_secret_setting.sql\napplied 008_server_details.sql\napplied 009_library_deleted.sql\napplied 010_ingest.sql\napplied 011_catalogue.sql\n" {
		t.Errorf("migrate = %q, %v", applied, applyErr)
	}
	if againErr != nil || again != "nothing to apply\n" {
		t.Errorf("second migrate = %q, %v", again, againErr)
	}
	if afterErr != nil || after != "applied: 001_schema.sql, 002_credential_owner.sql, 003_upstream_state.sql, 004_sign_in.sql, 005_token_name.sql, 006_audit_retention.sql, 007_secret_setting.sql, 008_server_details.sql, 009_library_deleted.sql, 010_ingest.sql, 011_catalogue.sql\n" {
		t.Errorf("db-check after = %q, %v", after, afterErr)
	}
}
