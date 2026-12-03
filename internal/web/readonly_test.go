package web_test

import (
	"net/http"
	"testing"

	"github.com/vavallee/tallyfin/internal/testdb"
	"github.com/vavallee/tallyfin/internal/web"
)

// C13: no GET changes anything. Every GET route runs as an admin against a
// database holding rows a careless handler might touch.
func TestRoutes_NoUnsafeEffectOnGET(t *testing.T) {
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	owner, app := schema.Pool(t, testdb.RoleOwner), schema.Pool(t, testdb.RoleApp)
	for _, statement := range []string{
		`insert into account (role, is_owner, display_name) values ('admin', true, 'a')`,
		`insert into session (token_hmac, key_id, account_id, idle_expires_at, expires_at)
		 select '\x01', 'k', id, now() + interval '1 hour', now() + interval '1 day' from account`,
		`insert into api_token (public_id, secret_hmac, key_id, account_id, name, scopes)
		 select 'p', '\x02', 'k', id, 'n', '{history:read}' from account`,
	} {
		if _, err := owner.Exec(t.Context(), statement); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	d := deps()
	d.Ready = map[string]web.Check{"database": app.Ping, "cache": web.WritableDir(t.TempDir())}
	_, call := serveAs(t, d)
	before := testdb.Snapshot(t, owner)

	for _, route := range web.Routes(d) {
		if route.Method != http.MethodGet {
			continue
		}
		if w := call("admin", route.Method, route.Path); w.Code != http.StatusOK {
			t.Errorf("GET %s = %d %s; a route that does not run proves nothing", route.Path, w.Code, w.Body)
		}
	}

	if after := testdb.Snapshot(t, owner); before == "" || after != before {
		t.Errorf("a GET changed the database\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
