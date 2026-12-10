package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const playsPath = "/api/v1/plays"

func playID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

type historyWorld struct {
	*world
	t                                *testing.T
	server, alice, bob, films, shows int64
}

func (h historyWorld) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.owner.Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

func (h historyWorld) id(sql string, args ...any) (id int64) {
	h.t.Helper()
	if err := h.owner.QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// newHistory has two plays of a film by alice in one group, a transcoded episode
// by bob, an episode alice did not watch long enough to count, and a film bob is
// playing now.
func newHistory(t *testing.T) historyWorld {
	t.Helper()
	h := historyWorld{world: newWorld(t, deps()), t: t}
	h.exec(`insert into upstream (kind, base_url) values ('jellyfin', 'http://jellyfin.test')`)
	h.server = h.id(`insert into server (upstream_id, name, jellyfin_system_id) select id, 's', 'sys' from upstream returning id`)
	h.alice = h.id(`insert into jellyfin_user (server_id, jellyfin_user_id, name) values ($1, 'ua', 'alice') returning id`, h.server)
	h.bob = h.id(`insert into jellyfin_user (server_id, jellyfin_user_id, name) values ($1, 'ub', 'bob') returning id`, h.server)
	h.films = h.id(`insert into library (server_id, jellyfin_item_id, name) values ($1, 'lf', 'Films') returning id`, h.server)
	h.shows = h.id(`insert into library (server_id, jellyfin_item_id, name) values ($1, 'ls', 'Shows') returning id`, h.server)
	h.exec(`insert into media_item (server_id, library_id, jellyfin_item_id, kind, name, provider_ids)
		values ($1, $2, 'film', 'Movie', 'The Film', '{"Tmdb":"11"}')`, h.server, h.films)
	h.exec(`insert into media_item (server_id, library_id, jellyfin_item_id, kind, name, series_item_id, season_item_id)
		values ($1, $2, 'episode', 'Episode', 'Pilot', 'series', 'season')`, h.server, h.shows)
	h.play(1, h.alice, "film", "2026-01-01T10:00:00Z", 600, "group_id = '"+playID(1)+"'")
	h.play(2, h.alice, "film", "2026-01-02T10:00:00Z", 1200, "group_id = '"+playID(1)+"', watched = true, percent = 95")
	h.play(3, h.bob, "episode", "2026-01-03T10:00:00Z", 300,
		`group_id = '`+playID(3)+`', client = 'Android TV', device_name = 'Den', device_type = 'TV', remote_address = '192.0.2.7',
		title_snapshot = '{"seriesName":"Some Series","index":1,"parentIndex":2}', class = 'episode'`)
	h.play(4, h.alice, "episode", "2026-01-04T10:00:00Z", 5, "counted = false, class = 'episode'")
	h.play(5, h.bob, "film", "2026-01-05T10:00:00Z", 60, "counted = false, state = 'open', stopped_at = null")
	h.exec(`insert into play_stream (play_id, kind, segment, valid_from, source, decision, delivered, transcode_reasons)
		values ($1, 'video', 1, now(), '{"codec":"hevc"}', 'transcode', '{"codec":"h264"}', '{VideoCodecNotSupported}')`, playID(3))
	h.exec(`insert into stream_change (play_id, changed_at, position_ticks, changes, cause)
		values ($1, now(), 10, '[{"field":"play_method","before":"DirectPlay","after":"Transcode"}]', 'play_method')`, playID(3))
	return h
}

func (h historyWorld) play(n int, user int64, item, started string, seconds int, set string) {
	h.t.Helper()
	h.exec(`insert into play (id, server_id, user_id, media_item_id, jellyfin_item_id, title, started_at, stopped_at,
			last_observed_at, play_ms, class, source, state)
		select $1, $2, $3, id, jellyfin_item_id, name, $5::timestamptz, $5::timestamptz + make_interval(secs => $6),
			$5::timestamptz, $6 * 1000, 'movie', 'live', 'closed' from media_item where jellyfin_item_id = $4`,
		playID(n), h.server, user, item, started, seconds)
	h.exec(`update play set `+set+` where id = $1`, playID(n))
}

type playsAnswer struct {
	status int
	text   string
	Items  []struct {
		ID         string   `json:"id"`
		GroupCount int      `json:"groupCount"`
		PlayIDs    []string `json:"playIds"`
		PlayMs     int64    `json:"playMs"`
		Percent    *float64 `json:"percent"`
		Watched    bool     `json:"watched"`
		Address    string   `json:"address"`
		Decision   string   `json:"decision"`
	} `json:"items"`
	Total            int   `json:"total"`
	Filtered         int   `json:"filtered"`
	DurationMs       int64 `json:"durationMs"`
	FilteredDuration int64 `json:"filteredDurationMs"`
}

// numbers are the plays the rows are led by, as in playID.
func (a playsAnswer) numbers() string {
	out := make([]string, len(a.Items))
	for i, item := range a.Items {
		out[i] = strings.TrimLeft(item.ID[len(item.ID)-12:], "0")
	}
	return strings.Join(out, ",")
}

func (h historyWorld) plays(role, query string) playsAnswer {
	h.t.Helper()
	got := h.request(request{path: playsPath + "?" + query, cookies: h.signedIn(role)})
	conforms(h.t, spec(h.t), http.MethodGet, playsPath, got)
	answer := playsAnswer{status: got.Code, text: got.Body.String()}
	if err := json.Unmarshal(got.Body.Bytes(), &answer); err != nil && got.Code == http.StatusOK {
		h.t.Fatal(err)
	}
	return answer
}

// Each parameter of Tautulli's get_history (webserve.py) has an equivalent.
func TestPlays_EveryTautulliFilterHasEquivalent(t *testing.T) {
	h := newHistory(t)
	cookies := h.signedIn("admin")
	for _, c := range []struct{ tautulli, query, want string }{
		{"(none)", "", "5,3,2"},
		{"user", "user=bob", "5,3"},
		{"user_id", fmt.Sprintf("userId=%d", h.alice), "2"},
		{"rating_key", "itemId=film", "5,2"},
		{"parent_rating_key", "parentId=season", "3"},
		{"grandparent_rating_key", "grandparentId=series", "3"},
		{"start_date", "startDate=2026-01-03", "3"},
		{"start_date in a time zone", "startDate=2026-01-04&timeZone=Pacific/Kiritimati", "3"},
		{"before", "before=2026-01-02", "2"},
		{"after", "after=2026-01-03", "5,3"},
		{"section_id", fmt.Sprintf("libraryId=%d", h.films), "5,2"},
		{"media_type", "mediaType=episode", "3"},
		{"media_type, several", "mediaType=episode,movie", "5,3,2"},
		{"transcode_decision", "decision=transcode", "3"},
		{"transcode_decision, direct", "decision=direct_play", "5,2"},
		{"guid", "providerId=Tmdb:11", "5,2"},
		{"reference_id", "groupId=" + playID(1) + "&grouping=false", "2,1"},
		{"grouping", "grouping=false", "5,3,2,1"},
		{"include_activity", "includeActivity=false", "3,2"},
		{"search a title", "search=PILOT", "3"},
		{"search a series", "search=some+ser", "3"},
		{"search a player", "search=den", "3"},
		{"search is literal", "search=%25", ""},
		{"order_column and order_dir", "sort=duration&order=asc", "5,3,2"},
		{"order_column user", "sort=user&order=asc", "2,3,5"},
		{"start and length", "offset=1&limit=1", "3"},
		{"(counted, P3)", "counted=all", "5,4,3,2"},
		{"(uncounted only)", "counted=false", "4"},
		{"(server)", fmt.Sprintf("serverId=%d", h.server+1), ""},
	} {
		got := h.request(request{path: playsPath + "?" + c.query, cookies: cookies})
		var answer playsAnswer
		if err := json.Unmarshal(got.Body.Bytes(), &answer); err != nil || got.Code != http.StatusOK || answer.numbers() != c.want {
			t.Errorf("%s (%s): %d %q, want %q %s", c.tautulli, c.query, got.Code, answer.numbers(), c.want, got.Body)
		}
	}
}

// include_archived: a user or library named in the filter shows regardless.
func TestPlays_ArchivedAreLeftOutUnlessNamed(t *testing.T) {
	h := newHistory(t)
	h.exec(`update jellyfin_user set archived_at = now() where id = $1`, h.bob)

	got := h.plays("admin", "").numbers()
	all := h.plays("admin", "includeArchived=true").numbers()
	named := h.plays("admin", fmt.Sprintf("userId=%d", h.bob)).numbers()
	h.exec(`update jellyfin_user set archived_at = null`)
	h.exec(`update library set archived_at = now() where id = $1`, h.shows)
	library := h.plays("admin", "").numbers()

	if got != "2" || all != "5,3,2" || named != "5,3" || library != "5,2" {
		t.Errorf("%s %s %s %s", got, all, named, library)
	}
}

func TestPlays_SortFieldOutsideClosedSetRefused(t *testing.T) {
	h := newHistory(t)
	for _, query := range []string{
		"sort=remote_address%3Bdrop+table+play", "sort=id", "order=sideways", "limit=0", "limit=201", "offset=-1",
		"startDate=yesterday", "timeZone=Nowhere/City", "mediaType=film", "decision=maybe", "counted=maybe",
		"grouping=2", "userId=alice", "groupId=1", "providerId=Tmdb", "search=" + strings.Repeat("a", 201),
	} {
		if got := h.plays("admin", query); got.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", query, got.status, got.text)
		}
	}
}

func TestPlays_GroupedRowsAggregate(t *testing.T) {
	h := newHistory(t)

	got := h.plays("admin", fmt.Sprintf("userId=%d", h.alice))

	if len(got.Items) != 1 {
		t.Fatal(got.text)
	}
	row := got.Items[0]
	if row.GroupCount != 2 || strings.Join(row.PlayIDs, " ") != playID(1)+" "+playID(2) || row.PlayMs != 1_800_000 ||
		!row.Watched || row.Percent == nil || *row.Percent != 95 {
		t.Errorf("%s", got.text)
	}
}

func TestPlays_FooterTotals(t *testing.T) {
	h := newHistory(t)

	got := h.plays("admin", "mediaType=episode")

	if got.Total != 3 || got.Filtered != 1 || got.DurationMs != 2_160_000 || got.FilteredDuration != 300_000 {
		t.Errorf("%s", got.text)
	}
}

// B31: the scope is part of the query, so a page is full of the caller's rows.
func TestPlays_ScopeFilterBeforeLimit(t *testing.T) {
	h := newHistory(t)
	h.exec(`delete from play`)
	h.exec(`insert into play (id, server_id, user_id, jellyfin_item_id, title, started_at, last_observed_at, source, state, play_ms)
		select ('00000000-0000-4000-9000-' || lpad(n::text, 12, '0'))::uuid, $1,
			case when n % 100 = 0 then $2::bigint else $3::bigint end, 'x', 'x',
			timestamptz '2026-01-01' + make_interval(secs => n), now(), 'live', 'closed', 1000
		from generate_series(1, 1000) n`, h.server, h.alice, h.bob)
	h.exec(`insert into account_jellyfin_user (account_id, user_id) values ($1, $2)`, h.ids["user"], h.alice)

	got := h.plays("user", "limit=10")

	if len(got.Items) != 10 || got.Total != 10 || got.Filtered != 10 || got.DurationMs != 10_000 {
		t.Errorf("%d rows of %d: %d", len(got.Items), got.Total, got.DurationMs)
	}
}

func TestPlays_AUserIsNotShownAddresses(t *testing.T) {
	h := newHistory(t)
	h.exec(`insert into account_jellyfin_user (account_id, user_id) values ($1, $2)`, h.ids["user"], h.bob)

	viewer := h.plays("viewer", "mediaType=episode")
	user := h.plays("user", "mediaType=episode")
	searched := h.plays("user", "search=192.0.2")

	if len(viewer.Items) != 1 || viewer.Items[0].Address != "192.0.2.7" || viewer.Items[0].Decision != "transcode" ||
		len(user.Items) != 1 || user.Items[0].Address != "" || len(searched.Items) != 0 ||
		len(h.plays("viewer", "search=192.0.2").Items) != 1 {
		t.Errorf("%s\n%s\n%s", viewer.text, user.text, searched.text)
	}
}

func TestPlay_DetailHasStreamsAndChanges(t *testing.T) {
	h := newHistory(t)
	h.exec(`insert into play_participant (play_id, user_id) values ($1, $2)`, playID(3), h.alice)
	h.exec(`insert into account_jellyfin_user (account_id, user_id) values ($1, $2)`, h.ids["user"], h.bob)
	detail := func(role, id string) (int, string) {
		t.Helper()
		got := h.request(request{path: playsPath + "/" + id, cookies: h.signedIn(role)})
		conforms(t, spec(t), http.MethodGet, playsPath+"/{id}", got)
		return got.Code, got.Body.String()
	}

	code, text := detail("admin", playID(3))
	_, own := detail("user", playID(3))
	others, _ := detail("user", playID(1))
	missing, _ := detail("admin", playID(99))
	junk, _ := detail("admin", "junk")

	for _, want := range []string{`"streams":[{"kind":"video","segment":1`, `"codec":"hevc"`, `"codec":"h264"`,
		`"VideoCodecNotSupported"`, `"cause":"play_method"`, `"participants":["alice"]`, `"unobservedMs":0`} {
		if code != http.StatusOK || !strings.Contains(text, want) {
			t.Errorf("%d: no %s in %s", code, want, text)
		}
	}
	if strings.Contains(own, "192.0.2.7") || strings.Contains(own, `"participants":["alice"]`) ||
		others != http.StatusNotFound || missing != http.StatusNotFound || junk != http.StatusNotFound {
		t.Errorf("%s %d %d %d", own, others, missing, junk)
	}
}

func TestPlays_DeleteIsAuditedAndForAdministrators(t *testing.T) {
	h := newHistory(t)
	remove := func(role, body string) (int, string) {
		t.Helper()
		got := h.request(request{method: http.MethodDelete, path: playsPath, body: body, cookies: h.signedIn(role)})
		if got.Code != http.StatusForbidden {
			conforms(t, spec(t), http.MethodDelete, playsPath, got)
		}
		return got.Code, got.Body.String()
	}
	ids := `{"ids":["` + playID(1) + `","` + playID(2) + `","` + playID(5) + `"]}`

	refused, _ := remove("viewer", ids)
	empty, _ := remove("admin", `{"ids":[]}`)
	junk, _ := remove("admin", `{"ids":["1"]}`)
	many, _ := remove("admin", `{"ids":[`+strings.Repeat(`"`+playID(1)+`",`, 1000)+`"`+playID(2)+`"]}`)
	code, text := remove("admin", ids)

	if refused != http.StatusForbidden || empty != http.StatusBadRequest || junk != http.StatusBadRequest ||
		many != http.StatusBadRequest || code != http.StatusOK || !strings.Contains(text, `"deleted":2`) {
		t.Errorf("%d %d %d %d %d %s", refused, empty, junk, many, code, text)
	}
	var audited int
	if err := h.owner.QueryRow(t.Context(), `select count(*) from audit_event where action = 'history.deleted'
		and target = '2 plays'`).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("%d audit events, %v", audited, err)
	}
}
