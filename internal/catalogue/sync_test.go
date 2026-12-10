package catalogue_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

// instant is a clock whose waits take no time.
type instant struct{}

func (instant) Now() time.Time                                   { return time.Now() }
func (instant) Sleep(ctx context.Context, _ time.Duration) error { return ctx.Err() }

// meddled lets a test fail or act on a request on its way to the server.
type meddled struct {
	catalogue.Gateway
	before func(outbound.Request) error
}

func (m *meddled) Do(ctx context.Context, id int64, req outbound.Request) (*outbound.Response, error) {
	if m.before != nil {
		if err := m.before(req); err != nil {
			return nil, err
		}
	}
	return m.Gateway.Do(ctx, id, req)
}

type world struct {
	t       *testing.T
	pool    *pgxpool.Pool
	fake    *fake.Fake
	gateway *meddled
	sync    *catalogue.Service
	server  int64
	films   int64
	queued  []string
}

var (
	filmsID = fixture.ID(10)
	showsID = fixture.ID(11)
)

// long ago, so that an incremental pass has no reason to see it again.
var old = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

func film(n int, name string) fake.Item {
	id := fixture.ID(uint64(100 + n)) // #nosec G115 -- a small count
	return fake.Item{
		ID: id, Name: name, Type: "Movie", Library: filmsID, Runtime: time.Hour,
		Created: old.Add(time.Duration(n) * time.Second), Saved: old,
		Sources: []fake.Source{{ID: id, Container: "mkv", Size: 1000, VideoCodec: "h264"}},
	}
}

func shows() []fake.Item {
	series := fake.Item{ID: fixture.ID(20), Name: "series", Type: "Series", Library: showsID, Created: old, Saved: old}
	season := fake.Item{ID: fixture.ID(21), Name: "season", Type: "Season", Library: showsID, Series: series.ID, Created: old, Saved: old}
	episode := fake.Item{
		ID: fixture.ID(22), Name: "episode", Type: "Episode", Library: showsID, Series: series.ID, Season: season.ID,
		Index: 3, ParentIndex: 1, Created: old, Saved: old,
	}
	return []fake.Item{series, season, episode}
}

func newWorld(t *testing.T, items ...fake.Item) *world {
	t.Helper()
	w := &world{t: t, pool: testdb.New(t)}
	w.fake = fake.New(fake.Options{State: fake.State{Items: items}})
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
	w.gateway = &meddled{Gateway: manager}
	w.sync = catalogue.New(store.NewCatalogue(w.pool), configured, w.gateway,
		func(_ context.Context, kind, dedupe string, payload []byte) (bool, error) {
			w.queued = append(w.queued, kind+" "+dedupe+" "+string(payload))
			return true, nil
		})
	w.sync.Pause = 0
	w.exec(`insert into library (server_id, jellyfin_item_id, name) values ($1, $2, 'Films'), ($1, $3, 'Shows')`,
		w.server, filmsID, showsID)
	if err := w.pool.QueryRow(t.Context(), `select id from library where name = 'Films'`).Scan(&w.films); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) run() error {
	w.t.Helper()
	return w.sync.Run(w.t.Context(), nil)
}

func (w *world) mustRun() {
	w.t.Helper()
	if err := w.run(); err != nil {
		w.t.Fatal(err)
	}
}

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

func (w *world) set(items ...fake.Item) {
	w.t.Helper()
	if err := w.fake.Set(w.t.Context(), fake.State{Items: items}); err != nil {
		w.t.Fatal(err)
	}
}

// due makes the next run a full one, as a week passing would.
func (w *world) due() {
	w.exec(`update library set full_synced_at = full_synced_at - interval '7 days'`)
}

const held = `select name, removed_at is not null from media_item`

func TestCatalogue_FullSyncStoresItemsFilesAndHierarchy(t *testing.T) {
	trailer := film(2, "trailer")
	trailer.ExtraType = "Trailer"
	w := newWorld(t, append(shows(), film(1, "film"), trailer)...)

	w.mustRun()

	items := w.rows(`select i.name, i.kind, l.name, series.name, season.name, i.parent_index, i.index_number
		from media_item i join library l on l.id = i.library_id
		left join media_item series on series.id = i.series_id left join media_item season on season.id = i.season_id`)
	files := w.rows(`select i.name, s.container, s.size_bytes, t.type, t.codec from media_item i
		join media_source s on s.media_item_id = i.id join media_stream t on t.media_source_id = s.id`)
	want := `(episode,Episode,Shows,series,season,1,3) (film,Movie,Films,,,,) ` +
		`(season,Season,Shows,series,,,) (series,Series,Shows,,,,)`
	if items != want || files != "(film,mkv,1000,Video,h264)" {
		t.Errorf("%s\n%s", items, files)
	}
}

// A page is 200 items; each starts a little before the last one ended.
func TestCatalogue_IncrementalRequestsOnlyChangedItems(t *testing.T) {
	var films []fake.Item
	for i := range 450 {
		films = append(films, film(i, "film "+strconv.Itoa(i)))
	}
	w := newWorld(t, films...)
	w.mustRun()
	full := w.fake.Count("GET /Items")
	films[7].Name, films[7].Saved = "renamed", time.Now()
	w.set(films...)

	w.mustRun()

	// Films: starts 0, 190, 380, and 570 which is empty; Shows: one empty page.
	// Then Films: the changed item and an empty page; Shows: one empty page.
	incremental := w.fake.Count("GET /Items") - full
	if full != 5 || incremental != 3 {
		t.Errorf("full %d requests, incremental %d", full, incremental)
	}
	if got := w.rows(`select count(*), count(*) filter (where name = 'renamed') from media_item`); got != "(450,1)" {
		t.Error(got)
	}
}

func TestCatalogue_FailedPageNeverMarksRemoved(t *testing.T) {
	var films []fake.Item
	for i := range 300 {
		films = append(films, film(i, "film "+strconv.Itoa(i)))
	}
	w := newWorld(t, films...)
	w.mustRun()
	w.due()
	w.set(films[1:]...)
	w.gateway.before = func(req outbound.Request) error {
		if start := req.Query["startIndex"]; len(start) == 1 && start[0] != "0" {
			return errors.New("the second page fails")
		}
		return nil
	}

	err := w.run()

	if got := w.rows(`select count(*) from media_item where removed_at is not null`); err == nil || got != "(0)" {
		t.Errorf("%v %s", err, got)
	}
}

func TestCatalogue_OnlyAFullSyncMarksRemoved(t *testing.T) {
	w := newWorld(t, film(1, "kept"), film(2, "gone"))
	w.mustRun()

	w.set(film(1, "kept"))
	w.mustRun()
	after := w.rows(held)
	w.due()
	w.mustRun()
	full := w.rows(held)
	w.set(film(1, "kept"), film(2, "gone"))
	w.due()
	w.mustRun()

	if after != "(gone,f) (kept,f)" || full != "(gone,t) (kept,f)" || w.rows(held) != "(gone,f) (kept,f)" {
		t.Errorf("incremental %s\nfull %s\nback %s", after, full, w.rows(held))
	}
}

// An item deleted while a pass is reading moves the later ones to earlier
// positions. None of them may be taken for removed.
func TestCatalogue_DeletionDuringAPassLosesNothing(t *testing.T) {
	var films []fake.Item
	for i := range 300 {
		films = append(films, film(i, "film "+strconv.Itoa(i)))
	}
	w := newWorld(t, films...)
	w.mustRun()
	w.due()
	pages := 0
	w.gateway.before = func(outbound.Request) error {
		if pages++; pages == 2 {
			w.set(films[1:]...)
		}
		return nil
	}

	w.mustRun()

	if got := w.rows(`select count(*) from media_item where removed_at is not null`); got != "(0)" {
		t.Error(got)
	}
}

func TestCatalogue_ItemsOfADeletedLibraryAreRemoved(t *testing.T) {
	w := newWorld(t, append(shows(), film(1, "film"))...)
	w.mustRun()

	w.exec(`update library set deleted_at = now() where name = 'Shows'`)
	w.mustRun()

	if got := w.rows(held); got != "(episode,t) (film,f) (season,t) (series,t)" {
		t.Error(got)
	}
}

// A forced resync reads everything again, files included.
func TestCatalogue_ResyncReadsTheWholeLibraryAgain(t *testing.T) {
	w := newWorld(t, film(1, "film"))
	w.mustRun()
	w.exec(`update media_source set size_bytes = 1`)

	queued, err := w.sync.Resync(t.Context(), w.films)
	_, unknown := w.sync.Resync(t.Context(), 999999)

	id, server := strconv.FormatInt(w.films, 10), strconv.FormatInt(w.server, 10)
	payload := `{"server":` + server + `,"library":` + id + `}`
	want := "catalogue library:" + id + " " + payload
	if err != nil || !queued || len(w.queued) != 1 || w.queued[0] != want || !errors.Is(unknown, catalogue.ErrNotFound) {
		t.Fatalf("%v %v %v %q", queued, err, unknown, w.queued)
	}
	before := w.fake.Count("GET /Items")
	if err := w.sync.Run(t.Context(), json.RawMessage(payload)); err != nil {
		t.Fatal(err)
	}
	if got := w.rows(`select size_bytes from media_source`); got != "(1000)" || w.fake.Count("GET /Items")-before != 2 {
		t.Errorf("%s, %d requests", got, w.fake.Count("GET /Items")-before)
	}
}

// Rewriting every file row on every pass would churn a large library: 10.11
// answers an incremental pass with all of it.
func TestCatalogue_UnchangedFilesAreNotRewritten(t *testing.T) {
	w := newWorld(t, film(1, "film"))
	w.mustRun()
	before := w.rows(`select id from media_stream`)

	w.due()
	w.mustRun()

	if got := w.rows(`select id from media_stream`); got != before {
		t.Errorf("%s then %s", before, got)
	}
}

func TestCatalogue_PlaysStoredBeforeTheItemAreLinked(t *testing.T) {
	w := newWorld(t, film(1, "film"))
	w.exec(`insert into jellyfin_user (server_id, jellyfin_user_id, name) values ($1, $2, 'one')`, w.server, fixture.ID(1))
	w.exec(`insert into play (server_id, user_id, jellyfin_item_id, title, started_at, last_observed_at, state, source)
		select server_id, id, $1, 'film', now(), now(), 'open', 'live' from jellyfin_user`, film(1, "film").ID)

	w.mustRun()

	if got := w.rows(`select i.name from play p join media_item i on i.id = p.media_item_id`); got != "(film)" {
		t.Error(got)
	}
}

// PostgreSQL holds no NUL byte; a name with one must not stop the pass.
func TestCatalogue_ANulByteInANameIsDropped(t *testing.T) {
	w := newWorld(t, film(1, "fi\x00lm"))

	w.mustRun()

	if got := w.rows(`select name from media_item`); got != "(film)" {
		t.Error(got)
	}
}

func TestCatalogue_RecentlyAddedStoresTheNewestAndRemovesNothing(t *testing.T) {
	w := newWorld(t, film(1, "first"))
	w.mustRun()
	w.set(film(2, "added"))

	err := w.sync.RunRecent(t.Context(), nil)

	if got := w.rows(held); err != nil || got != "(added,f) (first,f)" {
		t.Errorf("%v %s", err, got)
	}
}

func TestCatalogue_RemovedServerIsDone(t *testing.T) {
	w := newWorld(t)
	w.exec(`delete from server`)

	if err := w.sync.Run(t.Context(), []byte(`{"server":`+strconv.FormatInt(w.server, 10)+`}`)); err != nil {
		t.Error(err)
	}
}

func TestCatalogue_RequestQueuesOncePerServer(t *testing.T) {
	w := newWorld(t)

	_, err := w.sync.Request(t.Context(), w.server)

	id := strconv.FormatInt(w.server, 10)
	if err != nil || len(w.queued) != 1 || w.queued[0] != `catalogue server:`+id+` {"server":`+id+`}` {
		t.Errorf("%v %q", err, w.queued)
	}
}
