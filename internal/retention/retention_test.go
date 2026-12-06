package retention_test

import (
	"net/netip"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/retention"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

var defaults = retention.Policy{AddressDays: 90, StoreAddresses: true, RawPayloadDays: 30, AuditDays: 365}

// fixture has rows of several ages, written by the owner; retention runs as
// the application role, as a three-role installation does.
type fixture struct {
	t          *testing.T
	owner, app *pgxpool.Pool
}

const (
	old    = 100 // days
	recent = 80
)

func newFixture(t *testing.T) *fixture {
	t.Helper()
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	f := &fixture{t, schema.Pool(t, testdb.RoleOwner), schema.Pool(t, testdb.RoleApp)}
	f.exec(`insert into account (role, display_name) values ('admin', 'a')`)
	f.exec(`insert into upstream (kind, base_url) values ('jellyfin', 'http://jellyfin.test')`)
	f.exec(`insert into server (upstream_id, name, jellyfin_system_id) select id, 's', 'sys' from upstream`)
	f.exec(`insert into jellyfin_user (server_id, jellyfin_user_id, name) select id, 'u', 'u' from server`)
	return f
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.owner.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *fixture) strings(sql string) []string {
	f.t.Helper()
	rows, err := f.owner.Query(f.t.Context(), sql)
	if err != nil {
		f.t.Fatal(err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		f.t.Fatal(err)
	}
	return found
}

// addressed writes one row with the address to every table that holds one.
func (f *fixture) addressed(tag, address string, daysOld int) {
	f.t.Helper()
	at := time.Now().AddDate(0, 0, -daysOld)
	f.exec(`insert into session (token_hmac, key_id, account_id, address, created_at, last_seen_at, expires_at)
		select $1, 'k', id, $2, $3, $3, $3 from account limit 1`, []byte(tag), address, at)
	f.exec(`insert into api_token (public_id, secret_hmac, key_id, account_id, name, scopes, last_used_at, last_used_address)
		select $1, 'x', 'k', id, $1, '{}', $3, $2 from account limit 1`, tag, address, at)
	f.exec(`insert into audit_event (occurred_at, action, outcome, address, target) values ($3, 'a', 'success', $2, $1)`,
		tag, address, at)
	f.exec(`insert into play (server_id, user_id, jellyfin_item_id, title, started_at, last_observed_at, source, remote_address)
		select s.id, u.id, $1, 't', $3, $3, 'live', $2 from server s, jellyfin_user u`, tag, address, at)
}

// addresses lists "table tag address" for every addressed table.
func (f *fixture) addresses() map[string]string {
	f.t.Helper()
	found := map[string]string{}
	for table, query := range map[string]string{
		"session": `select convert_from(token_hmac, 'utf8') || '=' || coalesce(address::text, 'none') from session`,
		"token":   `select public_id || '=' || coalesce(last_used_address::text, 'none') from api_token`,
		"audit":   `select target || '=' || coalesce(address::text, 'none') from audit_event`,
		"play":    `select jellyfin_item_id || '=' || coalesce(remote_address::text, 'none') from play`,
	} {
		for _, line := range f.strings(query) {
			tag, address, _ := cut(line)
			found[table+" "+tag] = address
		}
	}
	return found
}

func cut(line string) (string, string, bool) {
	for i := range line {
		if line[i] == '=' {
			return line[:i], line[i+1:], true
		}
	}
	return line, "", false
}

func (f *fixture) run(policy retention.Policy) map[string]int64 {
	f.t.Helper()
	changed, err := retention.Run(f.t.Context(), store.NewRetention(f.app), policy, time.Now())
	if err != nil {
		f.t.Fatalf("Run: %v", err)
	}
	return changed
}

func TestRetention_TruncatesIPv4To24AndIPv6To48After90Days(t *testing.T) {
	f := newFixture(t)
	f.addressed("v4", "192.0.2.77", old)
	f.addressed("v6", "2001:db8:1234:5678::9", old)
	f.addressed("new", "192.0.2.77", recent)

	first := f.run(defaults)
	again := f.run(defaults)

	got := f.addresses()
	for _, table := range []string{"session", "token", "audit", "play"} {
		// A single-host inet prints with its full mask.
		if got[table+" v4"] != "192.0.2.0/32" || got[table+" v6"] != "2001:db8:1234::/128" || got[table+" new"] != "192.0.2.77/32" {
			t.Errorf("%s: v4 %s, v6 %s, recent %s", table, got[table+" v4"], got[table+" v6"], got[table+" new"])
		}
	}
	if first["addresses_truncated"] != 8 || again["addresses_truncated"] != 0 {
		t.Errorf("changed %d, then %d", first["addresses_truncated"], again["addresses_truncated"])
	}
	for _, table := range []string{"session", "audit_event", "play"} {
		if marked := f.strings(`select 'x' from ` + table + ` where address_truncated_at is not null`); len(marked) != 2 {
			t.Errorf("%s: %d rows marked truncated", table, len(marked))
		}
	}
}

func TestRetention_NeverStoreLeavesNoAddress(t *testing.T) {
	f := newFixture(t)
	f.addressed("today", "192.0.2.77", 0)
	f.addressed("week", "192.0.2.77", retention.MinAddressDays+1)
	never := defaults
	never.StoreAddresses = false

	f.run(never)

	got := f.addresses()
	for key, address := range got {
		// An audit row keeps what it already holds until it is old enough for
		// the application to be allowed to change it.
		want := "none"
		if key == "audit today" {
			want = "192.0.2.77/32"
		}
		if address != want {
			t.Errorf("%s = %s, want %s", key, address, want)
		}
	}
}

// The stores keep no address when told so.
func TestRetention_NeverStoreWritersKeepNone(t *testing.T) {
	f := newFixture(t)
	from := netip.MustParseAddr("192.0.2.77")
	f.exec(`insert into api_token (public_id, secret_hmac, key_id, account_id, name, scopes)
		select 'p', 'x', 'k', id, 'n', '{}' from account`)
	accounts := store.NewAccounts(f.app).WithoutAddresses()

	sessionErr := accounts.CreateSession(t.Context(), session(f, from))
	changed, touchErr := accounts.TouchToken(t.Context(), 1, time.Now(), from, time.Minute)
	auditErr := store.NewAudit(f.app).WithoutAddresses().AppendEvent(t.Context(),
		audit.Event{Occurred: time.Now(), Action: "a", Outcome: "success", Address: from, Target: "t"})

	got := f.addresses()
	if sessionErr != nil || touchErr != nil || auditErr != nil || changed {
		t.Fatalf("%v, %v, %v, new address %v", sessionErr, touchErr, auditErr, changed)
	}
	for key, address := range got {
		if address != "none" {
			t.Errorf("%s = %s", key, address)
		}
	}
	if len(got) != 3 {
		t.Errorf("rows = %v", got)
	}
}

func TestRetention_HistoryUnlimitedByDefault(t *testing.T) {
	f := newFixture(t)
	f.addressed("ancient", "192.0.2.1", 4000)
	f.addressed("new", "192.0.2.1", 1)

	f.run(defaults)
	kept := f.strings(`select jellyfin_item_id from play order by 1`)
	limited := defaults
	limited.HistoryDays = 30
	changed := f.run(limited)

	if len(kept) != 2 || changed["plays_purged"] != 1 || len(f.strings(`select jellyfin_item_id from play`)) != 1 {
		t.Errorf("kept %v, changed %v", kept, changed)
	}
}

func TestRetention_PurgesOldRows(t *testing.T) {
	f := newFixture(t)
	for tag, days := range map[string]int{"old": 31, "new": 29} {
		f.exec(`insert into raw_payload (server_id, received_at, source, message_type, document, payload_hash)
			select id, $2, 'ws', $1, '{}', convert_to($1, 'UTF8') from server`, tag, time.Now().AddDate(0, 0, -days))
		f.exec(`insert into job (kind, status, created_at) values ($1, 'done', $2)`, tag, time.Now().AddDate(0, 0, -days))
	}
	f.exec(`insert into job (kind, status, created_at) values ('queued', 'queued', now() - interval '400 days')`)
	for tag, days := range map[string]int{"old": 366, "new": 364} {
		f.exec(`insert into audit_event (occurred_at, action, outcome) values ($2, $1, 'success')`,
			tag, time.Now().AddDate(0, 0, -days))
	}

	changed := f.run(defaults)

	raw := f.strings(`select message_type from raw_payload`)
	events := f.strings(`select action from audit_event`)
	queued := f.strings(`select kind from job order by 1`)
	if len(raw) != 1 || raw[0] != "new" || len(events) != 1 || events[0] != "new" || len(queued) != 2 {
		t.Errorf("raw %v, audit %v, jobs %v (changed %v)", raw, events, queued, changed)
	}
}

// C16: the application can remove old audit rows only through these two
// functions, and they refuse recent ones.
func TestRoles_AppRoleCanOnlyRemoveOldAuditRows(t *testing.T) {
	f := newFixture(t)
	for tag, days := range map[string]int{"old": 40, "recent": 20} {
		f.exec(`insert into audit_event (occurred_at, action, outcome, address) values ($2, $1, 'success', '192.0.2.1')`,
			tag, time.Now().AddDate(0, 0, -days))
	}
	refused := func(sql string) {
		_, err := f.app.Exec(t.Context(), sql)
		var state *pgconn.PgError
		if err == nil || !asPg(err, &state) {
			t.Errorf("%s: %v", sql, err)
		}
	}

	refused(`delete from audit_event`)
	refused(`update audit_event set address = null`)
	refused(`select audit_purge(now(), 100)`)
	refused(`select audit_purge(now() - interval '28 days', 100)`)
	refused(`select audit_purge(null, 100)`)
	refused(`select audit_forget_addresses(now(), false, 100)`)
	refused(`select audit_forget_addresses(null, false, 100)`)
	var purged int64
	err := f.app.QueryRow(t.Context(), `select audit_purge(now() - interval '30 days', 100)`).Scan(&purged)

	if err != nil || purged != 1 || len(f.strings(`select action from audit_event where address is not null`)) != 1 {
		t.Errorf("purged %d, %v", purged, err)
	}
	var executable bool
	err = f.owner.QueryRow(t.Context(), `select has_function_privilege('tallyfin_ro', 'audit_purge(timestamptz, integer)', 'execute')`).
		Scan(&executable)
	if err != nil || executable {
		t.Errorf("the read-only role may purge: %v %v", executable, err)
	}
}

// A raw payload holds the viewer's address as Jellyfin sent it, so it goes when
// addresses are cut and not when it is 30 days old.
func TestRetention_RawPayloadAddressesFollowTheAddressPolicy(t *testing.T) {
	f := newFixture(t)
	for tag, days := range map[string]int{"old": old, "recent": recent} {
		f.exec(`insert into raw_payload (server_id, received_at, source, message_type, document, payload_hash)
			select id, $2, 'ws', $1, '{"Id":"s","RemoteEndPoint":"192.0.2.77"}', convert_to($1, 'UTF8') from server`,
			tag, time.Now().AddDate(0, 0, -days))
	}
	hasAddress := `select message_type || '=' || (document ? 'RemoteEndPoint')::text from raw_payload order by 1`
	policy := defaults
	policy.RawPayloadDays = 365

	f.run(policy)
	truncated := f.strings(hasAddress)
	policy.StoreAddresses = false
	f.run(policy)
	forgotten := f.strings(hasAddress)

	if len(truncated) != 2 || truncated[0] != "old=false" || truncated[1] != "recent=true" ||
		len(forgotten) != 2 || forgotten[0] != "old=false" || forgotten[1] != "recent=false" {
		t.Errorf("after truncation %v, after forgetting %v", truncated, forgotten)
	}
}

func TestRetention_PurgesConnectionHistoryWithTheAuditLog(t *testing.T) {
	f := newFixture(t)
	for tag, days := range map[string]int{"old": 366, "new": 364} {
		f.exec(`insert into ingest_connection (server_id, occurred_at, status, outcome)
			select id, $2, 'down', $1 from server`, tag, time.Now().AddDate(0, 0, -days))
	}

	f.run(defaults)

	if got := f.strings(`select outcome from ingest_connection`); len(got) != 1 || got[0] != "new" {
		t.Errorf("kept %v", got)
	}
}
