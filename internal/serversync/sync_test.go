package serversync_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
	"github.com/vavallee/tallyfin/internal/serversync"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

// instant is a clock whose waits take no time.
type instant struct{}

func (instant) Now() time.Time                                   { return time.Now() }
func (instant) Sleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }

type world struct {
	t       *testing.T
	pool    *pgxpool.Pool
	fake    *fake.Fake
	sync    *serversync.Service
	server  int64
	queued  []string
	userOne string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, pool: testdb.New(t), userOne: fixture.ID(1)}
	w.fake = fake.New(fake.Options{State: fake.State{
		Users: []fake.User{{ID: fixture.ID(1), Name: "one", Admin: true}, {ID: fixture.ID(2), Name: "two"}},
		Libraries: []fake.Library{
			{ID: fixture.ID(10), Name: "Films", CollectionType: "movies"},
			{ID: fixture.ID(11), Name: "Shows", CollectionType: "tvshows"},
		},
	}})
	t.Cleanup(w.fake.Close)
	secrets, err := secretbox.NewRing(secretbox.Key{ID: "k1", Material: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	macs, err := mac.NewRing(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	upstreams := store.NewUpstreams(w.pool)
	manager, err := outbound.NewManager(outbound.ManagerConfig{
		Registry: upstreams, States: upstreams, Secrets: secrets, MACs: macs, Clock: instant{}, InstallID: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	configured := servers.New(store.NewServers(w.pool), upstreams, manager, secrets)
	added, err := configured.Add(t.Context(), servers.Input{URL: w.fake.URL(), APIKey: fake.APIKey})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	w.server = added.ID
	w.sync = serversync.New(store.NewDirectory(w.pool), configured, manager,
		func(_ context.Context, dedupe string, payload []byte) (bool, error) {
			w.queued = append(w.queued, dedupe+" "+string(payload))
			return true, nil
		})
	return w
}

func (w *world) run(kind string) error {
	w.t.Helper()
	payload, err := json.Marshal(serversync.Payload{Server: w.server, Kind: kind})
	if err != nil {
		w.t.Fatal(err)
	}
	return w.sync.Run(w.t.Context(), payload)
}

// rows is a query's rows as lines of text.
func (w *world) rows(sql string) string {
	w.t.Helper()
	var out string
	err := w.pool.QueryRow(w.t.Context(), `select coalesce(string_agg(t::text, ' ' order by t::text), '') from (`+sql+`) t`).Scan(&out)
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) set(state fake.State) {
	w.t.Helper()
	if err := w.fake.Set(w.t.Context(), state); err != nil {
		w.t.Fatal(err)
	}
}

const (
	users     = `select name, is_admin, deleted_at is not null from jellyfin_user`
	libraries = `select name, collection_type, deleted_at is not null from library`
)

func TestSync_StoresUsersAndLibraries(t *testing.T) {
	w := newWorld(t)

	err := w.run("")

	if err != nil || w.rows(users) != "(one,t,f) (two,f,f)" ||
		w.rows(libraries) != "(Films,movies,f) (Shows,tvshows,f)" {
		t.Errorf("%v\n%s\n%s", err, w.rows(users), w.rows(libraries))
	}
}

func TestSync_OneKindLeavesTheOther(t *testing.T) {
	w := newWorld(t)

	err := w.run("libraries")

	if err != nil || w.rows(users) != "" || w.rows(libraries) == "" || w.fake.Count("GET /Users") != 0 {
		t.Errorf("%v\n%s\n%s", err, w.rows(users), w.rows(libraries))
	}
}

func TestSync_UnavailableNeverDeletesUsers(t *testing.T) {
	w := newWorld(t)
	if err := w.run(""); err != nil {
		t.Fatal(err)
	}
	before := w.rows(`select * from jellyfin_user`) + w.rows(`select * from library`)

	w.fake.Inject(fake.Fault{Kind: fake.Unavailable})
	err := w.run("")

	if err == nil || w.rows(`select * from jellyfin_user`)+w.rows(`select * from library`) != before {
		t.Errorf("%v\n%s", err, w.rows(users))
	}
}

// A real server always has a user, so none is not an answer to act on (C20).
func TestSync_NoUsersAtAllIsAFailure(t *testing.T) {
	w := newWorld(t)
	if err := w.run("users"); err != nil {
		t.Fatal(err)
	}

	w.fake.SetDocument("GET /Users", []byte(`[]`))
	err := w.run("users")

	if err == nil || w.rows(users) != "(one,t,f) (two,f,f)" {
		t.Errorf("%v\n%s", err, w.rows(users))
	}
}

func TestSync_RenamedUserMatchedByID(t *testing.T) {
	w := newWorld(t)
	if err := w.run("users"); err != nil {
		t.Fatal(err)
	}
	w.exec(`update jellyfin_user set friendly_name = 'Friend', keep_history = false, archived_at = now() where name = 'two'`)

	w.set(fake.State{Users: []fake.User{{ID: fixture.ID(1), Name: "one", Admin: true}, {ID: fixture.ID(2), Name: "renamed"}}})
	err := w.run("users")

	got := w.rows(`select name, friendly_name, keep_history, archived_at is not null from jellyfin_user`)
	if err != nil || got != "(one,,t,f) (renamed,Friend,f,t)" {
		t.Errorf("%v %s", err, got)
	}
}

// A successful answer without a row marks it deleted and keeps it; one that
// comes back is the same row.
func TestSync_MissingIsMarkedAndRestored(t *testing.T) {
	w := newWorld(t)
	if err := w.run(""); err != nil {
		t.Fatal(err)
	}
	ids := w.rows(`select id from jellyfin_user union all select id from library`)

	w.set(fake.State{Users: []fake.User{{ID: fixture.ID(1), Name: "one", Admin: true}}, Libraries: []fake.Library{}})
	errGone := w.run("")
	gone := w.rows(users) + " " + w.rows(libraries)
	w.set(fake.State{
		Users:     []fake.User{{ID: fixture.ID(1), Name: "one", Admin: true}, {ID: fixture.ID(2), Name: "two"}},
		Libraries: []fake.Library{{ID: fixture.ID(10), Name: "Films", CollectionType: "movies"}},
	})
	errBack := w.run("")

	if errGone != nil || gone != "(one,t,f) (two,f,t) (Films,movies,t) (Shows,tvshows,t)" {
		t.Errorf("%v %s", errGone, gone)
	}
	if errBack != nil || w.rows(users) != "(one,t,f) (two,f,f)" ||
		w.rows(libraries) != "(Films,movies,f) (Shows,tvshows,t)" ||
		w.rows(`select id from jellyfin_user union all select id from library`) != ids {
		t.Errorf("%v %s %s", errBack, w.rows(users), w.rows(libraries))
	}
}

func TestSync_AllServersWhenNoneIsNamed(t *testing.T) {
	w := newWorld(t)

	err := w.sync.Run(t.Context(), []byte(`{}`))

	if err != nil || w.rows(users) == "" || w.rows(libraries) == "" {
		t.Errorf("%v", err)
	}
}

// A job queued for a server since removed has nothing to do.
func TestSync_RemovedServerIsDone(t *testing.T) {
	w := newWorld(t)
	w.exec(`delete from server`)

	if err := w.run("users"); err != nil {
		t.Error(err)
	}
}

func TestSync_RequestQueuesOncePerServerAndKind(t *testing.T) {
	w := newWorld(t)
	id := strconv.FormatInt(w.server, 10)

	queued, err := w.sync.Request(t.Context(), w.server, "users")
	_, unknown := w.sync.Request(t.Context(), 999999, "users")
	_, badKind := w.sync.Request(t.Context(), w.server, "everything")

	want := "server:" + id + `:users {"server":` + id + `,"kind":"users"}`
	if err != nil || !queued || strings.Join(w.queued, "|") != want || unknown == nil || badKind == nil {
		t.Errorf("%v %v %v %v %q", queued, err, unknown, badKind, w.queued)
	}
}

// The catalogue is read once the libraries are known.
func TestSync_LibrariesReadIsReported(t *testing.T) {
	w := newWorld(t)
	var reported []int64
	w.sync.LibrariesRead = func(_ context.Context, server int64) { reported = append(reported, server) }

	errUsers := w.run("users")
	errBoth := w.run("")
	w.fake.Inject(fake.Fault{Kind: fake.Unavailable})
	errDown := w.run("libraries")

	if errUsers != nil || errBoth != nil || errDown == nil || len(reported) != 1 || reported[0] != w.server {
		t.Errorf("%v %v %v %v", errUsers, errBoth, errDown, reported)
	}
}
