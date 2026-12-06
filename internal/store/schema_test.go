package store_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

// entities is every entity of docs/ARCHITECTURE.md section 4, with the join
// tables the data scope needs.
var entities = []string{
	"server", "upstream", "upstream_state", "credential",
	"jellyfin_user", "person", "account", "account_jellyfin_user", "identity", "session", "api_token", "audit_event",
	"library", "jellyfin_user_library", "media_item", "media_source", "media_stream",
	"play", "play_stream", "stream_change", "play_participant", "raw_payload",
	"ingest_state", "ingest_connection",
	"notification_agent", "notification_rule", "notification_event", "notification_delivery", "recently_added_pending",
	"newsletter", "newsletter_issue", "export", "import_run", "setting", "setting_secret", "job", "schedule", "installation",
}

func TestSchema_HasEveryEntity(t *testing.T) {
	pool := testdb.New(t)

	for _, name := range entities {
		if !tableExists(t, pool, name) {
			t.Errorf("no table %s", name)
		}
	}
}

func TestSchema_HasPrivacyColumns(t *testing.T) {
	pool := testdb.New(t)
	columns := map[string][]string{
		"jellyfin_user":         {"keep_history", "excluded"},
		"library":               {"keep_history", "excluded"},
		"play":                  {"remote_address", "address_truncated_at"},
		"audit_event":           {"address", "address_truncated_at"},
		"session":               {"address", "address_truncated_at"},
		"raw_payload":           {"received_at"},
		"notification_delivery": {"body_purged_at"},
		"export":                {"expires_at"},
	}
	for table, names := range columns {
		for _, column := range names {
			var found bool
			err := pool.QueryRow(t.Context(),
				`select exists(select 1 from information_schema.columns
				 where table_schema = current_schema() and table_name = $1 and column_name = $2)`,
				table, column).Scan(&found)
			if err != nil || !found {
				t.Errorf("no column %s.%s (%v)", table, column, err)
			}
		}
	}
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func expectState(t *testing.T, pool *pgxpool.Pool, state, sql string) {
	t.Helper()
	_, err := pool.Exec(t.Context(), sql)
	if got := sqlState(err); got != state {
		t.Errorf("%s: SQLSTATE %q (%v), want %s", sql, got, err, state)
	}
}

const (
	uniqueViolation       = "23505"
	insufficientPrivilege = "42501"
)

// The path from an account to the plays it may see is two joins, in SQL.
func TestSchema_DataScopeJoinPath(t *testing.T) {
	pool := testdb.New(t)
	exec(t, pool, `insert into upstream (id, kind, base_url) overriding system value values (1, 'jellyfin', 'http://jellyfin.invalid')`)
	exec(t, pool, `insert into server (id, upstream_id, name, jellyfin_system_id) overriding system value values (1, 1, 's', 'sys')`)
	exec(t, pool, `insert into jellyfin_user (id, server_id, jellyfin_user_id, name) overriding system value values (1, 1, 'a', 'a'), (2, 1, 'b', 'b')`)
	exec(t, pool, `insert into account (id, role, display_name) overriding system value values (1, 'user', 'a')`)
	exec(t, pool, `insert into account_jellyfin_user (account_id, user_id) values (1, 1)`)
	exec(t, pool, `insert into play (server_id, user_id, title, jellyfin_item_id, started_at, last_observed_at, source)
		values (1, 1, 'mine', 'i', now(), now(), 'live'), (1, 2, 'theirs', 'i', now(), now(), 'live')`)

	var titles string
	err := pool.QueryRow(t.Context(), `select string_agg(p.title, ',') from play p
		join account_jellyfin_user s on s.user_id = p.user_id where s.account_id = $1`, 1).Scan(&titles)

	if err != nil || titles != "mine" {
		t.Errorf("scoped plays = %q, %v", titles, err)
	}
}

func TestSchema_JobDedupeKeyUniqueOnlyWhileActive(t *testing.T) {
	pool := testdb.New(t)
	insert := `insert into job (kind, dedupe_key, status) values ('k', 'd', '%s')`
	exec(t, pool, strings.Replace(insert, "%s", "done", 1))
	exec(t, pool, strings.Replace(insert, "%s", "queued", 1))

	expectState(t, pool, uniqueViolation, strings.Replace(insert, "%s", "running", 1))
}

func TestRoles_AppRoleCannotUpdateOrDeleteAuditEvent(t *testing.T) {
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	app := schema.Pool(t, testdb.RoleApp)
	// The writer itself needs no more than the role has.
	if err := store.NewAudit(app).AppendEvent(t.Context(), audit.Event{Action: "sign_in", Outcome: audit.Success}); err != nil {
		t.Fatal(err)
	}

	expectState(t, app, insufficientPrivilege, `update audit_event set outcome = 'failure'`)
	expectState(t, app, insufficientPrivilege, `delete from audit_event`)
	expectState(t, app, insufficientPrivilege, `truncate audit_event`)
}

func TestRoles_AppRoleCannotChangeSchemaOrLedger(t *testing.T) {
	app := testdb.New(t)

	expectState(t, app, insufficientPrivilege, `create table sneaky (id int)`)
	expectState(t, app, insufficientPrivilege, `delete from schema_migrations`)
	expectState(t, app, insufficientPrivilege, `truncate play`)
}

func TestRoles_ReadOnlyReadsDataButNoCredentials(t *testing.T) {
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	ro := schema.Pool(t, testdb.RoleReadOnly)

	exec(t, ro, `select * from play`)
	expectState(t, ro, insufficientPrivilege, `delete from play`)
	for _, secret := range []string{"credential", "identity", "session", "api_token", "setting_secret"} {
		expectState(t, ro, insufficientPrivilege, `select * from `+secret)
	}
}

func TestSchema_StatementTimeoutSetForAppRole(t *testing.T) {
	app := testdb.New(t) // a plain connection: only the role's setting applies

	var timeout string
	if err := app.QueryRow(t.Context(), `show statement_timeout`).Scan(&timeout); err != nil {
		t.Fatal(err)
	}
	if timeout != "30s" {
		t.Errorf("statement_timeout = %s, want 30s", timeout)
	}
}

// A single-role database has no role setting, so the pool sets its own.
func TestOpen_SetsStatementTimeoutAndApplicationName(t *testing.T) {
	testdb.NewSchema(t)
	pool, err := store.Open(t.Context(), testdb.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	var timeout, name string
	err = pool.QueryRow(t.Context(), `select current_setting('statement_timeout'), current_setting('application_name')`).Scan(&timeout, &name)

	if err != nil || timeout != "30s" || name != "tallyfin" {
		t.Errorf("timeout, application_name = %q, %q, %v", timeout, name, err)
	}
}

func TestOpen_ErrorDoesNotContainThePassword(t *testing.T) {
	_, err := store.Open(t.Context(), "postgres://u:canary-password@127.0.0.1:not-a-port/db")

	if err == nil || strings.Contains(err.Error(), "canary-password") {
		t.Errorf("err = %v", err)
	}
}
