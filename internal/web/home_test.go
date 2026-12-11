package web_test

import (
	"net/http"
	"strings"
	"testing"
)

// Every role reads the layout of the home page; only an administrator, through
// the settings, changes it.
func TestHome_LayoutFromSettings(t *testing.T) {
	w := newWorld(t, deps())
	read := func(role string) string {
		t.Helper()
		got := w.request(request{path: "/api/v1/home", cookies: w.signedIn(role)})
		conforms(t, spec(t), http.MethodGet, "/api/v1/home", got)
		return strings.TrimSpace(got.Body.String())
	}
	change := func(body string) int {
		t.Helper()
		return w.request(request{method: http.MethodPatch, path: "/api/v1/settings", body: body, cookies: w.signedIn("admin")}).Code
	}

	plain := read("user")
	for _, bad := range []string{
		`{"home.sections":"activity,weather"}`, `{"home.sections":"activity,activity"}`,
		`{"home.stat_cards":"top_books"}`, `{"home.hidden_libraries":"1,x"}`, `{"home.days":0}`,
		`{"home.rows":51}`, `{"home.metric":"size"}`,
	} {
		if code := change(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
	code := change(`{"home.sections":"recently_added,statistics","home.stat_cards":"top_users",
		"home.hidden_libraries":"3,5","home.days":7,"home.rows":50,"home.metric":"duration"}`)
	changed := read("viewer")
	none := change(`{"home.sections":"","home.stat_cards":""}`)

	want := `{"sections":["activity","statistics","libraries","recently_added"],"statCards":["top_movies","popular_movies",` +
		`"top_tv","popular_tv","top_music","popular_music","last_watched","top_libraries","top_users","top_platforms",` +
		`"most_concurrent"],"hiddenLibraries":[],"days":30,"metric":"plays","rows":10}`
	if plain != want {
		t.Errorf("%s", plain)
	}
	if code != http.StatusOK || changed != `{"sections":["recently_added","statistics"],"statCards":["top_users"],`+
		`"hiddenLibraries":[3,5],"days":7,"metric":"duration","rows":50}` {
		t.Errorf("%d %s", code, changed)
	}
	if none != http.StatusOK || !strings.Contains(read("admin"), `"sections":[],"statCards":[]`) {
		t.Errorf("%d %s", none, read("admin"))
	}
}
