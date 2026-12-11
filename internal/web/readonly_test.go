package web_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/live"
	"github.com/vavallee/tallyfin/internal/testdb"
	"github.com/vavallee/tallyfin/internal/web"
)

// C13: no GET changes anything but when the session it used was last seen.
func TestRoutes_NoUnsafeEffectOnGET(t *testing.T) {
	d := deps()
	open := activity(1, "999999", "a", "i1")
	open.Last = ingest.Document{Source: "ws", Body: []byte(`{}`)}
	d.Activity, d.Broker = &activityPort{open: []ingest.Activity{open}}, live.New(1, 1)
	d.Images = &pictures{}
	d.Ready = map[string]web.Check{"cache": web.WritableDir(t.TempDir())}
	w := newWorld(t, d)
	if _, err := w.owner.Exec(t.Context(), `insert into api_token (public_id, secret_hmac, key_id, account_id, name, scopes)
		select 'p', '\\x02', 'k', id, 'n', '{history:read}' from account where is_owner`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// The routes with an {id} are asked for 999999.
	if _, err := w.owner.Exec(t.Context(), `with u as (
			insert into upstream (kind, base_url) values ('jellyfin', 'http://jellyfin.invalid') returning id)
		insert into server (id, upstream_id, name, jellyfin_system_id) overriding system value
		select 999999, id, 'n', 'system' from u`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// A play is named by a UUID.
	if _, err := w.owner.Exec(t.Context(), `with u as (
			insert into jellyfin_user (server_id, jellyfin_user_id, name) values (999999, 'u', 'u') returning id)
		insert into play (id, server_id, user_id, jellyfin_item_id, title, started_at, last_observed_at, source)
		select $1, 999999, id, 'i', 't', now(), now(), 'live' from u`, playID(999999)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cookies := w.signedIn("admin")
	var seen time.Time
	age := `update session set last_seen_at = $1`
	if err := w.owner.QueryRow(t.Context(), `select last_seen_at - interval '1 hour' from session`).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if _, err := w.owner.Exec(t.Context(), age, seen); err != nil {
		t.Fatal(err)
	}
	before := testdb.Snapshot(t, w.owner)

	for _, route := range web.Routes(d) {
		// A stream does not end, so a recorder would wait for it for ever; what
		// it reads is what /api/v1/activity reads.
		if route.Method != http.MethodGet || route.Stream {
			continue
		}
		// A picture is named by more than a number.
		path := strings.Replace(route.Path, "{server}/{item}/{type}", "999999/"+itemA+"/Primary", 1)
		path = strings.Replace(path, "/plays/{id}", "/plays/"+playID(999999), 1)
		path = strings.Replace(path, "/stats/top", "/stats/top?dimension=user", 1)
		path = strings.Replace(path, "{id}/stats", "999999/stats", 1)
		if got := w.request(request{method: route.Method, path: path, cookies: cookies}); got.Code != http.StatusOK {
			t.Errorf("GET %s = %d %s; a route that does not run proves nothing", route.Path, got.Code, got.Body)
		}
	}

	touched := testdb.Snapshot(t, w.owner)
	if _, err := w.owner.Exec(t.Context(), age, seen); err != nil {
		t.Fatal(err)
	}
	if after := testdb.Snapshot(t, w.owner); after != before || touched == before {
		t.Errorf("a GET changed more than last_seen_at, or no session was used\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
