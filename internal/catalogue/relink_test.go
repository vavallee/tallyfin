package catalogue_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

// at is a film with a number, a file and provider ids.
func at(n int, name, path string, providers map[string]string) fake.Item {
	item := film(n, name)
	item.Path, item.ProviderIDs = path, providers
	return item
}

func tmdb(id string) map[string]string { return map[string]string{"Tmdb": id} }

// played stores a closed play of an item that has been synced.
func (w *world) played(item fake.Item, state string) {
	w.t.Helper()
	w.exec(`insert into jellyfin_user (server_id, jellyfin_user_id, name) values ($1, $2, 'one')
		on conflict do nothing`, w.server, fixture.ID(1))
	w.exec(`insert into play (server_id, user_id, media_item_id, jellyfin_item_id, title, started_at, last_observed_at, state, source)
		select i.server_id, u.id, i.id, i.jellyfin_item_id, i.name, now(), now(), $2, 'live'
		from media_item i, jellyfin_user u where i.jellyfin_item_id = $1`, item.ID, state)
}

const plays = `select p.jellyfin_item_id = i.jellyfin_item_id, i.path from play p join media_item i on i.id = p.media_item_id`

// replace has the first set of items give way to the second, as a full pass
// sees it.
func (w *world) replace(items ...fake.Item) {
	w.t.Helper()
	w.set(items...)
	w.due()
	w.mustRun()
}

// A renamed file is a new item to Jellyfin.
func TestRelink_RenamedFileRepointsPlaysInOneTransaction(t *testing.T) {
	before := at(1, "film", "/m/old.mkv", tmdb("5"))
	after := at(2, "film", "/m/new.mkv", tmdb("5"))
	w := newWorld(t, before)
	w.mustRun()
	w.played(before, "closed")

	w.replace(after)

	superseded := w.rows(`select o.path, n.path from media_item o join media_item n on n.id = o.superseded_by`)
	if got := w.rows(plays); got != "(t,/m/new.mkv)" || superseded != "(/m/old.mkv,/m/new.mkv)" {
		t.Errorf("%s %s", got, superseded)
	}
}

func TestRelink_AmbiguousMatchListedNotApplied(t *testing.T) {
	before := at(1, "film", "/m/old.mkv", tmdb("5"))
	w := newWorld(t, before)
	w.mustRun()
	w.played(before, "closed")

	w.replace(at(2, "film", "/m/a.mkv", tmdb("5")), at(3, "film", "/m/b.mkv", tmdb("5")))

	listed, err := w.sync.Ambiguous(t.Context())
	if got := w.rows(plays); got != "(t,/m/old.mkv)" || err != nil || len(listed) != 1 ||
		listed[0].Item.Path != "/m/old.mkv" || listed[0].Item.Plays != 1 || len(listed[0].Candidates) != 2 {
		t.Errorf("%s %v %+v", got, err, listed)
	}
}

func TestRelink_Matching(t *testing.T) {
	both := map[string]string{"Tmdb": "5", "Imdb": "tt5"}
	collection := func(movie string) map[string]string {
		return map[string]string{"TmdbCollection": "1", "Imdb": movie}
	}
	for name, c := range map[string]struct {
		before, after []fake.Item
		linkedTo      string // the path the play ends at
	}{
		"the same file name is preferred": {
			[]fake.Item{at(1, "film", "/old/x.mkv", tmdb("5"))},
			[]fake.Item{at(2, "film", "/new/x.mkv", tmdb("5")), at(3, "film", "/new/y.mkv", tmdb("5"))},
			"/new/x.mkv",
		},
		"a conflicting provider id is another item": {
			[]fake.Item{at(1, "film", "/old/x.mkv", both)},
			[]fake.Item{at(2, "film", "/new/x.mkv", map[string]string{"Tmdb": "6", "Imdb": "tt5"})},
			"/old/x.mkv",
		},
		"a shared collection is not a shared film": {
			[]fake.Item{at(1, "film", "/old/x.mkv", collection(""))},
			[]fake.Item{at(2, "sequel", "/new/y.mkv", map[string]string{"TmdbCollection": "1"})},
			"/old/x.mkv",
		},
		"without provider ids, a moved file": {
			[]fake.Item{at(1, "film", "/old/x.mkv", nil)},
			[]fake.Item{at(2, "film", `D:\new\x.mkv`, nil)},
			`D:\new\x.mkv`,
		},
		"without provider ids, another title under the same file name": {
			[]fake.Item{at(1, "film", "/old/movie.mkv", nil)},
			[]fake.Item{at(2, "other", "/new/movie.mkv", nil)},
			"/old/movie.mkv",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, c.before...)
			w.mustRun()
			w.played(c.before[0], "closed")

			w.replace(c.after...)

			if got := w.rows(`select i.path from play p join media_item i on i.id = p.media_item_id`); got != "("+quoted(c.linkedTo)+")" {
				t.Error(got)
			}
		})
	}
}

// An episode's file name says little: the series has to be the same.
func TestRelink_EpisodesOfDifferentSeriesAreNotMatched(t *testing.T) {
	series := func(n int, name string) fake.Item {
		return fake.Item{ID: fixture.ID(uint64(n)), Name: name, Type: "Series", Library: showsID} //nolint:gosec // G115: a small count
	}
	episode := func(n, of int) fake.Item {
		return fake.Item{
			ID: fixture.ID(uint64(n)), Name: "Pilot", Type: "Episode", Library: showsID, //nolint:gosec // G115: a small count
			Series: fixture.ID(uint64(of)), Index: 1, ParentIndex: 1, Path: "/s/S01E01.mkv", //nolint:gosec // G115: a small count
		}
	}
	w := newWorld(t, series(1, "one"), episode(2, 1))
	w.mustRun()
	w.played(episode(2, 1), "closed")

	w.replace(series(3, "two"), episode(4, 3))
	other := w.rows(`select i.jellyfin_item_id = p.jellyfin_item_id, i.removed_at is not null from play p join media_item i on i.id = p.media_item_id`)
	w.replace(series(5, "one"), episode(6, 5))

	got := w.rows(`select p.jellyfin_item_id from play p`)
	if other != "(t,t)" || got != "("+fixture.ID(6)+")" {
		t.Errorf("%s %s", other, got)
	}
}

// The worker still writes an open play, so it is moved once it is closed.
func TestRelink_AnOpenPlayIsMovedOnceItIsClosed(t *testing.T) {
	before := at(1, "film", "/m/old.mkv", tmdb("5"))
	w := newWorld(t, before)
	w.mustRun()
	w.played(before, "open")

	w.replace(at(2, "film", "/m/new.mkv", tmdb("5")))
	open := w.rows(plays)
	w.exec(`update play set state = 'closed'`)
	w.mustRun()

	if open != "(t,/m/old.mkv)" || w.rows(plays) != "(t,/m/new.mkv)" {
		t.Errorf("%s then %s", open, w.rows(plays))
	}
}

// Until every library has been read, a second candidate may be unread.
func TestRelink_NotAfterAFailedPass(t *testing.T) {
	before := at(1, "film", "/m/old.mkv", tmdb("5"))
	w := newWorld(t, before)
	w.mustRun()
	w.played(before, "closed")
	w.set(at(2, "film", "/m/new.mkv", tmdb("5")))
	w.due()
	w.gateway.before = func(req outbound.Request) error {
		if parent := req.Query["parentId"]; len(parent) == 1 && parent[0] == showsID {
			return errors.New("the second library fails")
		}
		return nil
	}

	err := w.run()

	if got := w.rows(plays); err == nil || got != "(t,/m/old.mkv)" {
		t.Errorf("%v %s", err, got)
	}
}

func TestRelink_AnItemThatReturnsIsNoLongerSuperseded(t *testing.T) {
	before := at(1, "film", "/m/old.mkv", tmdb("5"))
	after := at(2, "film", "/m/new.mkv", tmdb("5"))
	w := newWorld(t, before)
	w.mustRun()
	w.played(before, "closed")
	w.replace(after)

	w.replace(before)

	if got := w.rows(plays); got != "(t,/m/old.mkv)" {
		t.Error(got)
	}
}

// quoted is a value as PostgreSQL writes it in a row.
func quoted(value string) string {
	if !strings.Contains(value, `\`) {
		return value
	}
	return `"` + strings.ReplaceAll(value, `\`, `\\`) + `"`
}
