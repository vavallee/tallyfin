package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const span = "after=2026-01-01&before=2026-01-31"

type card struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Plays      int            `json:"plays"`
	DurationMs int64          `json:"durationMs"`
	Users      int            `json:"users"`
	Split      map[string]int `json:"split"`
}

// named is rows as "name plays/users".
func named(rows []card) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = fmt.Sprintf("%s %d/%d", r.Name, r.Plays, r.Users)
	}
	return strings.Join(out, ", ")
}

func (h historyWorld) stats(role, path, query string, into any) {
	h.t.Helper()
	got := h.request(request{path: "/api/v1/stats/" + path + "?" + query, cookies: h.signedIn(role)})
	conforms(h.t, spec(h.t), http.MethodGet, "/api/v1/stats/"+path, got)
	if got.Code != http.StatusOK {
		h.t.Fatalf("%s?%s: %d %s", path, query, got.Code, got.Body)
	}
	if err := json.Unmarshal(got.Body.Bytes(), into); err != nil {
		h.t.Fatal(err)
	}
}

type home struct {
	Cards struct {
		TopMovies, PopularMovies, TopTv, PopularTv, TopMusic, PopularMusic []card
		TopLibraries, TopUsers, TopPlatforms                               []card
		LastWatched                                                        []struct{ Name, User string }
		MostConcurrent                                                     *concurrent
		Libraries                                                          []struct {
			Name   string
			Counts map[string]int
		}
		RecentlyAdded []struct{ Name, Library string }
	}
}

type peak struct {
	Count int
	At    *string
}

type concurrent struct {
	All, DirectPlay, Copy, Transcode peak
}

func (h historyWorld) home(role, query string) home {
	h.t.Helper()
	got := h.request(request{path: "/api/v1/stats/home?" + query, cookies: h.signedIn(role)})
	conforms(h.t, spec(h.t), http.MethodGet, "/api/v1/stats/home", got)
	var out home
	var raw struct{ Cards map[string]json.RawMessage }
	if err := json.Unmarshal(got.Body.Bytes(), &raw); err != nil || got.Code != http.StatusOK {
		h.t.Fatalf("%s: %d %s", query, got.Code, got.Body)
	}
	for name, into := range map[string]any{
		"top_movies": &out.Cards.TopMovies, "popular_movies": &out.Cards.PopularMovies, "top_tv": &out.Cards.TopTv,
		"popular_tv": &out.Cards.PopularTv, "top_music": &out.Cards.TopMusic, "popular_music": &out.Cards.PopularMusic,
		"top_libraries": &out.Cards.TopLibraries, "top_users": &out.Cards.TopUsers, "top_platforms": &out.Cards.TopPlatforms,
		"last_watched": &out.Cards.LastWatched, "most_concurrent": &out.Cards.MostConcurrent,
		"libraries": &out.Cards.Libraries, "recently_added": &out.Cards.RecentlyAdded,
	} {
		if body, found := raw.Cards[name]; found {
			if err := json.Unmarshal(body, into); err != nil {
				h.t.Fatal(err)
			}
		}
	}
	return out
}

func TestHomeStats_Cards(t *testing.T) {
	h := newHistory(t)
	h.exec(`update media_item set date_created = '2025-12-01' where jellyfin_item_id = 'film'`)

	got := h.home("admin", span).Cards

	for name, c := range map[string]struct{ got, want string }{
		"top movies":     {named(got.TopMovies), "The Film 1/1"},
		"popular movies": {named(got.PopularMovies), "The Film 1/1"},
		"top tv":         {named(got.TopTv), "Some Series 1/1"},
		"popular tv":     {named(got.PopularTv), "Some Series 1/1"},
		"top music":      {named(got.TopMusic), ""},
		"libraries":      {named(got.TopLibraries), "Films 1/1, Shows 1/1"},
		"users":          {named(got.TopUsers), "alice 1/1, bob 1/1"},
		"platforms":      {named(got.TopPlatforms), "Android TV 1/1"},
		"last watched":   {fmt.Sprint(got.LastWatched), "[{The Film alice}]"},
		"library counts": {fmt.Sprint(got.Libraries), "[{Films map[Movie:1]} {Shows map[Episode:1]}]"},
		"recently added": {fmt.Sprint(got.RecentlyAdded), "[{The Film Films}]"},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", name, c.got, c.want)
		}
	}
	if m := got.MostConcurrent; m == nil || m.All.Count != 1 || m.Transcode.Count != 1 || m.Copy.Count != 0 {
		t.Errorf("%+v", got.MostConcurrent)
	}
}

func TestHomeStats_OneCardOnRequest(t *testing.T) {
	h := newHistory(t)

	got := h.home("admin", span+"&card=top_users&metric=duration&rows=1&grouping=false").Cards

	if named(got.TopUsers) != "alice 2/1" || got.TopMovies != nil || got.MostConcurrent != nil {
		t.Errorf("%+v", got)
	}
}

func TestHomeStats_TopTVGroupedBySeriesIDNotTitle(t *testing.T) {
	h := newHistory(t)
	h.exec(`delete from play`)
	h.exec(`insert into media_item (server_id, library_id, jellyfin_item_id, kind, name, series_item_id)
		values ($1, $2, 'e2', 'Episode', 'Two', 'remake'), ($1, $2, 'e3', 'Episode', 'Three', 'series')`, h.server, h.shows)
	// Two series share a title; one was renamed between plays.
	h.play(1, h.alice, "episode", "2026-01-01T10:00:00Z", 60, `class = 'episode', title_snapshot = '{"seriesName":"Same"}'`)
	h.play(2, h.alice, "e3", "2026-01-02T10:00:00Z", 60, `class = 'episode', title_snapshot = '{"seriesName":"Same, renamed"}'`)
	h.play(3, h.bob, "e2", "2026-01-03T10:00:00Z", 60, `class = 'episode', title_snapshot = '{"seriesName":"Same"}'`)

	got := h.home("admin", span).Cards.TopTv

	if len(got) != 2 || got[0].ID != "series" || got[0].Plays != 2 || got[1].ID != "remake" || got[1].Plays != 1 {
		t.Errorf("%+v", got)
	}
}

type series struct {
	Labels []string
	Series []struct {
		Name       string
		Plays      []int
		DurationMs []int64
	}
}

// at are the labels with plays.
func (s series) at() string {
	var out []string
	for _, line := range s.Series {
		for i, n := range line.Plays {
			if n > 0 {
				out = append(out, fmt.Sprintf("%s %s=%d", line.Name, s.Labels[i], n))
			}
		}
	}
	return strings.Join(out, ", ")
}

// L18: the clocks of London go forward at 01:00 UTC on 29 March 2026, those of
// New York did three weeks before.
func TestSeries_AcrossADaylightSavingTransitionInTwoZones(t *testing.T) {
	h := newHistory(t)
	h.exec(`delete from play`)
	h.play(1, h.alice, "film", "2026-03-29T00:30:00Z", 60, "counted = true")
	h.play(2, h.alice, "film", "2026-03-29T01:30:00Z", 60, "counted = true")

	for _, c := range []struct{ query, want string }{
		{"bucket=hour&timeZone=Europe/London", "movie 00=1, movie 02=1"},
		{"bucket=hour&timeZone=America/New_York", "movie 20=1, movie 21=1"},
		{"bucket=day&timeZone=Europe/London", "movie 2026-03-29=2"},
		{"bucket=day&timeZone=America/New_York", "movie 2026-03-28=2"},
		{"bucket=weekday&timeZone=Europe/London", "movie sunday=2"},
		{"bucket=weekday&timeZone=America/New_York", "movie saturday=2"},
	} {
		var got series
		h.stats("admin", "series", c.query+"&after=2026-03-01&before=2026-03-31", &got)
		if got.at() != c.want {
			t.Errorf("%s: %q, want %q", c.query, got.at(), c.want)
		}
	}
}

func TestSeries_BucketsAndDimensions(t *testing.T) {
	h := newHistory(t)

	var days, months, decisions series
	h.stats("admin", "series", "bucket=day&after=2025-12-31&before=2026-01-04", &days)
	h.stats("admin", "series", "bucket=month&before=2026-01-31", &months)
	h.stats("admin", "series", "dimension=decision&"+span, &decisions)

	if len(days.Labels) != 5 || days.at() != "episode 2026-01-03=1, movie 2026-01-01=1, movie 2026-01-02=1" ||
		len(months.Labels) != 12 || months.Labels[0] != "2025-02" || months.at() != "episode 2026-01=1, movie 2026-01=1" ||
		len(decisions.Labels) != 31 || decisions.at() != "direct_play 2026-01-01=1, direct_play 2026-01-02=1, transcode 2026-01-03=1" {
		t.Errorf("%q\n%q\n%q", days.at(), months.at(), decisions.at())
	}
}

// The zone and the first day of the week are the request's, else the account's,
// else the instance's.
func TestSeries_TimeZoneAndWeekStartFromPreferences(t *testing.T) {
	h := newHistory(t)
	read := func(query string) string {
		var got series
		h.stats("admin", "series", "bucket=weekday&"+span+query, &got)
		return got.Labels[0]
	}

	plain := read("")
	h.exec(`insert into setting (key, value) values ('locale.week_start', '"sunday"')`)
	instance := read("")
	h.exec(`update account set preferences = '{"weekStart":"saturday","timeZone":"Pacific/Kiritimati"}'`)
	account := read("")
	asked := read("&weekStart=monday")
	var hours series
	h.stats("admin", "series", "bucket=hour&"+span, &hours)

	if plain != "monday" || instance != "sunday" || account != "saturday" || asked != "monday" ||
		hours.at() != "episode 00=1, movie 00=1" {
		t.Errorf("%s %s %s %s %s", plain, instance, account, asked, hours.at())
	}
}

func TestTop_ClientsAndResolutions(t *testing.T) {
	h := newHistory(t)
	h.exec(`update play_stream set source = '{"width":3840,"height":1600}', delivered = '{"width":1920,"height":800}'`)
	var users, clients, source, delivered struct{ Rows []card }

	h.stats("admin", "top", "dimension=user&split=decision&"+span, &users)
	h.stats("admin", "top", "dimension=client&"+span, &clients)
	h.stats("admin", "top", "dimension=source_resolution&"+span, &source)
	h.stats("admin", "top", "dimension=delivered_resolution&split=decision&"+span, &delivered)

	if named(users.Rows) != "alice 1/1, bob 1/1" || users.Rows[1].Split["transcode"] != 1 ||
		users.Rows[0].Split["direct_play"] != 1 || named(clients.Rows) != "Android TV 1/1" ||
		len(source.Rows) != 1 || source.Rows[0].Name != "4k" ||
		len(delivered.Rows) != 1 || delivered.Rows[0].Name != "1080p" || delivered.Rows[0].Split["transcode"] != 1 {
		t.Errorf("%+v\n%+v\n%+v\n%+v", users, clients, source, delivered)
	}
}

// L16 over a scripted day, from the database.
func TestConcurrency_ScriptedDay(t *testing.T) {
	h := newHistory(t)
	h.exec(`delete from play`)
	h.play(1, h.alice, "film", "2026-01-01T23:00:00Z", 7200, "counted = true")
	h.play(2, h.bob, "film", "2026-01-02T00:30:00Z", 600, "initial_play_method = 'Transcode'")
	h.play(3, h.bob, "film", "2026-01-02T00:35:00Z", 600, "initial_play_method = 'Transcode'")
	h.play(4, h.alice, "film", "2026-01-02T00:36:00Z", 600, "counted = false") // too short to count
	var got struct {
		series
		Peak concurrent
	}

	h.stats("admin", "concurrency", "after=2026-01-02&before=2026-01-03", &got)

	lines := fmt.Sprint(got.Series)
	if got.Peak.All.Count != 3 || got.Peak.Transcode.Count != 2 || got.Peak.DirectPlay.Count != 1 ||
		*got.Peak.All.At != "2026-01-02T00:35:00Z" || fmt.Sprint(got.Labels) != "[2026-01-02 2026-01-03]" ||
		lines != "[{direct_play [1 0] []} {copy [0 0] []} {transcode [2 0] []} {all [3 0] []}]" {
		t.Errorf("%+v %s", got, lines)
	}
}

func TestStats_AUserSeesOnlyTheirOwn(t *testing.T) {
	h := newHistory(t)
	h.exec(`insert into account_jellyfin_user (account_id, user_id) values ($1, $2)`, h.ids["user"], h.alice)
	h.exec(`insert into jellyfin_user_library (user_id, library_id) values ($1, $2)`, h.alice, h.films)

	got := h.home("user", span).Cards
	var lines series
	h.stats("user", "series", span, &lines)

	if named(got.TopUsers) != "alice 1/1" || named(got.TopTv) != "" || len(got.Libraries) != 1 ||
		got.Libraries[0].Name != "Films" || lines.at() != "movie 2026-01-01=1, movie 2026-01-02=1" {
		t.Errorf("%+v\n%s", got, lines.at())
	}
}

func TestStats_BadParametersRefused(t *testing.T) {
	h := newHistory(t)
	cookies := h.signedIn("admin")
	for _, query := range []string{
		"home?rows=0", "home?rows=51", "home?card=nothing", "home?metric=size", "home?days=0", "home?after=x",
		"home?timeZone=Local", "home?userId=x", "series?bucket=year", "series?dimension=title",
		"series?weekStart=funday", "series?after=1000-01-01", "series?after=2026-01-02&before=2026-01-01",
		"top?dimension=title", "top", "top?dimension=user&split=client", "concurrency?bucket=hour",
	} {
		if got := h.request(request{path: "/api/v1/stats/" + query, cookies: cookies}); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", query, got.Code, got.Body)
		}
	}
}

func (h historyWorld) get(role, path, template string, into any) {
	h.t.Helper()
	got := h.request(request{path: path, cookies: h.signedIn(role)})
	conforms(h.t, spec(h.t), http.MethodGet, template, got)
	if got.Code != http.StatusOK {
		h.t.Fatalf("%s: %d %s", path, got.Code, got.Body)
	}
	if err := json.Unmarshal(got.Body.Bytes(), into); err != nil {
		h.t.Fatal(err)
	}
}

type totals struct {
	Windows []struct {
		Window     string
		Plays      int
		DurationMs int64
	}
}

func (t totals) String() string {
	var out []string
	for _, w := range t.Windows {
		out = append(out, fmt.Sprintf("%s %d %d", w.Window, w.Plays, w.DurationMs/1000))
	}
	return strings.Join(out, ", ")
}

// The statistics of one library, user or item: how much in each window, and
// who or what with.
func TestEntityStats(t *testing.T) {
	h := newHistory(t)
	h.exec(`update play set started_at = now() - interval '2 hours', stopped_at = now() where id = $1`, playID(2))
	h.exec(`update play set started_at = now() - interval '10 days', stopped_at = now() where id = $1`, playID(3))
	h.exec(`update play set started_at = now() - interval '40 days', stopped_at = now() where id = $1`, playID(1))
	library := fmt.Sprintf("/api/v1/libraries/%d/stats", h.films)
	user := fmt.Sprintf("/api/v1/users/%d/stats", h.alice)

	var ofLibrary, ofUser, ofSeries, ofSeason totals
	var users, itemUsers, players struct{ Rows []card }
	h.get("admin", library, "/api/v1/libraries/{id}/stats", &ofLibrary)
	h.get("admin", user, "/api/v1/users/{id}/stats", &ofUser)
	h.get("admin", "/api/v1/items/series/stats", "/api/v1/items/{id}/stats", &ofSeries)
	h.get("admin", "/api/v1/items/season/stats", "/api/v1/items/{id}/stats", &ofSeason)
	h.get("admin", library+"/users", "/api/v1/libraries/{id}/stats/users", &users)
	h.get("admin", "/api/v1/items/episode/stats/users", "/api/v1/items/{id}/stats/users", &itemUsers)
	h.get("admin", fmt.Sprintf("/api/v1/users/%d/stats/players", h.bob), "/api/v1/users/{id}/stats/players", &players)

	films := "24h 1 1200, 7d 1 1200, 30d 1 1200, all 1 1800" // the two plays are one group
	if ofLibrary.String() != films || ofUser.String() != films ||
		ofSeries.String() != "24h 0 0, 7d 0 0, 30d 1 300, all 1 300" || ofSeason.String() != ofSeries.String() ||
		named(users.Rows) != "alice 1/1" || named(itemUsers.Rows) != "bob 1/1" || named(players.Rows) != "Den 1/1" {
		t.Errorf("%s\n%s\n%s\n%+v %+v %+v", ofLibrary, ofUser, ofSeries, users, itemUsers, players)
	}
}

func TestEntityStats_AUserSeesOnlyTheirOwn(t *testing.T) {
	h := newHistory(t)
	h.exec(`insert into account_jellyfin_user (account_id, user_id) values ($1, $2)`, h.ids["user"], h.alice)
	var others totals
	var users struct{ Rows []card }

	h.get("user", fmt.Sprintf("/api/v1/users/%d/stats", h.bob), "/api/v1/users/{id}/stats", &others)
	h.get("user", "/api/v1/items/episode/stats/users", "/api/v1/items/{id}/stats/users", &users)

	if others.String() != "24h 0 0, 7d 0 0, 30d 0 0, all 0 0" || len(users.Rows) != 0 {
		t.Errorf("%s %+v", others, users)
	}
}
