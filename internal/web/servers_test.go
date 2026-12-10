package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	serversPath = "/api/v1/servers"
	apiKey      = "0123-not-a-real-key" // gitleaks:allow (made up)
)

// stub is a Jellyfin that answers only what onboarding asks, under any prefix.
type stub struct {
	*httptest.Server
	mu                       sync.Mutex
	prefix, id, version, key string
	refusal                  string // body of a 401 for every call that needs the key
	paths                    []string
}

func newStub(t *testing.T) *stub {
	t.Helper()
	s := &stub{id: "system-one", version: "12.4.0", key: apiKey}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *stub) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *stub) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = append(s.paths, r.URL.Path)
	path, found := strings.CutPrefix(r.URL.Path, s.prefix)
	info := map[string]any{"Id": s.id, "Version": s.version, "ServerName": "synthetic server", "StartupWizardCompleted": true}
	answers := map[string]any{
		"/System/Info/Public": info, "/System/Info": info,
		"/System/Configuration":         map[string]any{"MinResumePct": 5, "MaxResumePct": 90, "MinResumeDurationSeconds": 300},
		"/System/Configuration/network": map[string]any{"LocalNetworkSubnets": []string{"192.0.2.0/24"}},
	}
	answer, known := answers[path]
	switch {
	case !found || !known:
		w.WriteHeader(http.StatusNotFound)
	case path != "/System/Info/Public" && (s.refusal != "" || !strings.Contains(r.Header.Get("Authorization"), `Token="`+s.key+`"`)):
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(s.refusal))
	default:
		_ = json.NewEncoder(w).Encode(answer)
	}
}

type serverAPI struct {
	t       *testing.T
	w       *world
	cookies []*http.Cookie
}

func newServerAPI(t *testing.T) serverAPI {
	t.Helper()
	w := newWorld(t, deps())
	return serverAPI{t, w, w.signedIn("admin")}
}

type serverAnswer struct {
	status int
	text   string
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`

	JellyfinID   string   `json:"jellyfinId"`
	Version      string   `json:"version"`
	LocalSubnets []string `json:"localSubnets"`
	Thresholds   struct {
		MaxResumePct int `json:"maxResumePct"`
	} `json:"thresholds"`
	Warnings []string `json:"warnings"`

	Outcome string `json:"outcome"`
	Detail  string `json:"detail"`
	Code    string `json:"code"`
	Errors  []struct {
		Field, Code, Message string
	} `json:"errors"`
}

func (a serverAPI) call(method, path string, in any) serverAnswer {
	a.t.Helper()
	r := request{method: method, path: path, cookies: a.cookies}
	if in != nil {
		encoded, err := json.Marshal(in)
		if err != nil {
			a.t.Fatal(err)
		}
		r.body = string(encoded)
	}
	got := a.w.request(r)
	out := serverAnswer{status: got.Code, text: got.Body.String()}
	if got.Body.Len() > 0 {
		if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
			a.t.Fatalf("%s %s: %d %s", method, path, got.Code, got.Body)
		}
	}
	return out
}

func (a serverAPI) add(url string) serverAnswer {
	a.t.Helper()
	return a.call(http.MethodPost, serversPath, map[string]string{"url": url, "apiKey": apiKey})
}

func one(id int64, more ...string) string {
	return serversPath + "/" + strconv.FormatInt(id, 10) + strings.Join(more, "")
}

// upstreams counts what is left behind.
func (a serverAPI) upstreams() (upstreams, credentials int) {
	a.t.Helper()
	err := a.w.owner.QueryRow(context.Background(), `select (select count(*) from upstream), (select count(*) from credential)`).
		Scan(&upstreams, &credentials)
	if err != nil {
		a.t.Fatal(err)
	}
	return upstreams, credentials
}

func TestServers_AddReadsIdentityAndSettings(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)

	got := api.add(jellyfin.URL)

	if got.status != http.StatusCreated || got.JellyfinID != "system-one" || got.Version != "12.4.0" ||
		got.Name != "synthetic server" || got.Thresholds.MaxResumePct != 90 ||
		!slices.Equal(got.LocalSubnets, []string{"192.0.2.0/24"}) || len(got.Warnings) != 0 {
		t.Fatalf("%d %s", got.status, got.text)
	}
	if again := api.call(http.MethodGet, one(got.ID), nil); again.status != http.StatusOK || again.JellyfinID != "system-one" {
		t.Errorf("%d %s", again.status, again.text)
	}
	status := api.call(http.MethodGet, one(got.ID, "/status"), nil)
	if status.status != http.StatusOK || status.Outcome != "ok" {
		t.Errorf("%d %s", status.status, status.text)
	}
}

func TestServers_SameSystemIDTwiceRefused(t *testing.T) {
	api, first, second := newServerAPI(t), newStub(t), newStub(t)
	api.add(first.URL)

	got := api.add(second.URL)

	if got.status != http.StatusConflict || got.Code != "server_exists" {
		t.Errorf("%d %s", got.status, got.text)
	}
	if u, c := api.upstreams(); u != 1 || c != 1 {
		t.Errorf("%d upstreams and %d credentials remain", u, c)
	}
}

// Contract: the key goes in and never comes out.
func TestServers_CredentialWriteOnly(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	added := api.add(jellyfin.URL)

	answers := []serverAnswer{
		added,
		api.call(http.MethodGet, serversPath, nil),
		api.call(http.MethodGet, one(added.ID), nil),
		api.call(http.MethodGet, one(added.ID, "/status"), nil),
		api.call(http.MethodPost, one(added.ID, "/test"), nil),
		api.call(http.MethodPatch, one(added.ID), map[string]string{"apiKey": apiKey, "name": "renamed"}),
		api.call(http.MethodGet, "/api/v1/audit", nil),
	}

	for _, got := range answers {
		if got.status >= http.StatusBadRequest || strings.Contains(got.text, apiKey) {
			t.Errorf("%d %s", got.status, got.text)
		}
	}
	var stored []byte
	if err := api.w.owner.QueryRow(t.Context(), `select ciphertext from credential`).Scan(&stored); err != nil ||
		strings.Contains(string(stored), apiKey) {
		t.Errorf("stored in the clear: %v", err)
	}
	for _, action := range []string{"server.created", "server.updated"} {
		if !strings.Contains(answers[6].text, action) {
			t.Errorf("no %s in the audit log", action)
		}
	}
}

func TestServers_ProbeReturnsTypedOutcomeAndFirstLineOnly(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	added := api.add(jellyfin.URL)
	jellyfin.set(func() { jellyfin.refusal = "Access token " + apiKey + " is not valid.\nsecond line: internal detail" })

	for name, got := range map[string]serverAnswer{
		"test of a stored server": api.call(http.MethodPost, one(added.ID, "/test"), nil),
		"adding":                  api.add(jellyfin.URL),
	} {
		message := got.Detail
		if len(got.Errors) > 0 {
			message, got.Outcome = got.Errors[0].Message, got.Errors[0].Code
		}
		if got.Outcome != "credential_rejected" || !strings.HasPrefix(message, "Access token [REDACTED]") ||
			strings.Contains(got.text, "second line") || strings.Contains(got.text, apiKey) {
			t.Errorf("%s: %d %s", name, got.status, got.text)
		}
	}
	if u, _ := api.upstreams(); u != 1 {
		t.Errorf("%d upstreams after a refused add", u)
	}
}

func TestServers_URLWithBasePathKept(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	jellyfin.set(func() { jellyfin.prefix = "/media/jellyfin" })

	got := api.add(jellyfin.URL + "/media/jellyfin/")

	if got.status != http.StatusCreated || got.URL != jellyfin.URL+"/media/jellyfin" {
		t.Fatalf("%d %s", got.status, got.text)
	}
	jellyfin.set(func() {
		for _, path := range jellyfin.paths {
			if !strings.HasPrefix(path, "/media/jellyfin/") {
				t.Errorf("asked for %s", path)
			}
		}
	})
}

func TestServers_NothingIsSentToARefusedURLOrSavedOnFailure(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	for name, in := range map[string]map[string]string{
		"no url":       {"apiKey": apiKey},
		"no key":       {"url": jellyfin.URL},
		"metadata":     {"url": "http://169.254.169.254", "apiKey": apiKey},
		"a quote":      {"url": jellyfin.URL, "apiKey": `x", Client="y`},         //nolint:gosec // G101: made-up values that are refused
		"user in url":  {"url": "http://a:b@jellyfin.invalid", "apiKey": apiKey}, //nolint:gosec // G101: made-up values that are refused
		"bad deeplink": {"url": jellyfin.URL, "apiKey": apiKey, "deepLinkUrl": "javascript:alert(1)"},
	} {
		got := api.call(http.MethodPost, serversPath, in)
		if got.status != http.StatusBadRequest || got.Code != "validation_failed" || len(got.Errors) != 1 {
			t.Errorf("%s: %d %s", name, got.status, got.text)
		}
	}
	jellyfin.set(func() {
		if len(jellyfin.paths) != 0 {
			t.Errorf("asked %v", jellyfin.paths)
		}
		jellyfin.version = "10.10.7"
	})
	if got := api.add(jellyfin.URL); got.status != http.StatusUnprocessableEntity || got.Code != "unsupported_version" {
		t.Errorf("%d %s", got.status, got.text)
	}
	if u, c := api.upstreams(); u != 0 || c != 0 {
		t.Errorf("%d upstreams and %d credentials remain", u, c)
	}
}

// The stored key must not follow a new address: whoever can change the address
// would otherwise receive it.
func TestServers_ChangingTheAddressNeedsTheKeyAgain(t *testing.T) {
	api, jellyfin, elsewhere := newServerAPI(t), newStub(t), newStub(t)
	added := api.add(jellyfin.URL)

	got := api.call(http.MethodPatch, one(added.ID), map[string]string{"url": elsewhere.URL})

	if got.status != http.StatusBadRequest || len(got.Errors) != 1 || got.Errors[0].Field != "apiKey" {
		t.Errorf("%d %s", got.status, got.text)
	}
	elsewhere.set(func() {
		if len(elsewhere.paths) != 0 {
			t.Errorf("the new address was called: %v", elsewhere.paths)
		}
	})

	moved := api.call(http.MethodPatch, one(added.ID), map[string]string{"url": elsewhere.URL, "apiKey": apiKey})
	if moved.status != http.StatusOK || moved.URL != elsewhere.URL {
		t.Errorf("%d %s", moved.status, moved.text)
	}
	if u, c := api.upstreams(); u != 1 || c != 1 {
		t.Errorf("%d upstreams and %d credentials", u, c)
	}
}

func TestServers_AChangeMustReachTheSameServer(t *testing.T) {
	api, jellyfin, other := newServerAPI(t), newStub(t), newStub(t)
	other.set(func() { other.id = "system-two" })
	added := api.add(jellyfin.URL)

	got := api.call(http.MethodPatch, one(added.ID), map[string]string{"url": other.URL, "apiKey": apiKey})

	if got.status != http.StatusConflict || got.Code != "different_server" {
		t.Errorf("%d %s", got.status, got.text)
	}
	if kept := api.call(http.MethodGet, one(added.ID), nil); kept.URL != jellyfin.URL {
		t.Errorf("now at %s", kept.URL)
	}
	if u, c := api.upstreams(); u != 1 || c != 1 {
		t.Errorf("%d upstreams and %d credentials", u, c)
	}
}

func TestServers_Delete(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	added := api.add(jellyfin.URL)

	got := api.call(http.MethodDelete, one(added.ID), nil)

	if got.status != http.StatusNoContent {
		t.Fatalf("%d %s", got.status, got.text)
	}
	if u, c := api.upstreams(); u != 0 || c != 0 {
		t.Errorf("%d upstreams and %d credentials remain", u, c)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		if after := api.call(method, one(added.ID), nil); after.status != http.StatusNotFound {
			t.Errorf("%s after delete: %d", method, after.status)
		}
	}
}

func TestOpenAPI_ServerResponsesMatchTheDocument(t *testing.T) {
	doc := spec(t)
	api, jellyfin := newServerAPI(t), newStub(t)
	check := func(method, template, path, body string) {
		t.Helper()
		conforms(t, doc, method, template, api.w.request(request{method: method, path: path, body: body, cookies: api.cookies}))
	}
	add := `{"url":"` + jellyfin.URL + `","apiKey":"` + apiKey + `","deepLinkUrl":"https://jellyfin.invalid"}`
	check(http.MethodPost, serversPath, serversPath, add)
	check(http.MethodPost, serversPath, serversPath, add)
	check(http.MethodPost, serversPath, serversPath, `{}`)
	var id int64
	if err := api.w.owner.QueryRow(t.Context(), `select id from server`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	check(http.MethodGet, serversPath, serversPath, "")
	for _, path := range []string{one(id), one(999999)} {
		check(http.MethodGet, serversPath+"/{id}", path, "")
		check(http.MethodGet, serversPath+"/{id}/status", path+"/status", "")
		check(http.MethodPost, serversPath+"/{id}/test", path+"/test", "")
		check(http.MethodPost, serversPath+"/{id}/sync", path+"/sync?kind=users", "")
		check(http.MethodPost, serversPath+"/{id}/sync", path+"/sync", "")
		check(http.MethodPatch, serversPath+"/{id}", path, `{"name":"n"}`)
	}
	jellyfin.set(func() { jellyfin.key = "another" })
	check(http.MethodPost, serversPath, serversPath, add)
	check(http.MethodPost, serversPath+"/{id}/test", one(id, "/test"), "")
	check(http.MethodGet, serversPath+"/{id}/status", one(id, "/status"), "")
	check(http.MethodDelete, serversPath+"/{id}", one(id), "")
	check(http.MethodDelete, serversPath+"/{id}", one(id), "")
}

// History is not destroyed with the configuration that produced it.
func TestServers_DeleteWithHistoryRefused(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	added := api.add(jellyfin.URL)
	if _, err := api.w.owner.Exec(t.Context(), `with u as (
			insert into jellyfin_user (server_id, jellyfin_user_id, name) values ($1, 'a', 'a') returning id)
		insert into play (server_id, user_id, title, jellyfin_item_id, started_at, last_observed_at, source)
		select $1, id, 't', 'i', now(), now(), 'live' from u`, added.ID); err != nil {
		t.Fatalf("seed: %v", err)
	}

	got := api.call(http.MethodDelete, one(added.ID), nil)

	if got.status != http.StatusConflict || got.Code != "server_has_history" {
		t.Errorf("%d %s", got.status, got.text)
	}
	if u, c := api.upstreams(); u != 1 || c != 1 {
		t.Errorf("%d upstreams and %d credentials", u, c)
	}
}

func TestServers_SyncIsQueuedOnConnectAndOnDemand(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	queued := func() (keys string) {
		t.Helper()
		err := api.w.owner.QueryRow(t.Context(), `select coalesce(string_agg(dedupe_key, ' ' order by id), '') from job
			where kind = 'sync'`).Scan(&keys)
		if err != nil {
			t.Fatal(err)
		}
		return keys
	}
	added := api.add(jellyfin.URL)
	id := strconv.FormatInt(added.ID, 10)
	if got := queued(); got != "server:"+id+":" {
		t.Fatalf("on connect: %q", got)
	}

	first := api.call(http.MethodPost, one(added.ID, "/sync?kind=users"), nil)
	again := api.call(http.MethodPost, one(added.ID, "/sync?kind=users"), nil)
	bad := api.call(http.MethodPost, one(added.ID, "/sync?kind=films"), nil)
	none := api.call(http.MethodPost, one(999999, "/sync?kind=users"), nil)

	if first.status != http.StatusAccepted || !strings.Contains(first.text, `"queued":true`) ||
		again.status != http.StatusAccepted || !strings.Contains(again.text, `"queued":false`) ||
		bad.status != http.StatusBadRequest || none.status != http.StatusNotFound {
		t.Errorf("%d %s / %d %s / %d / %d", first.status, first.text, again.status, again.text, bad.status, none.status)
	}
	if got := queued(); got != "server:"+id+": server:"+id+":users" {
		t.Errorf("queued %q", got)
	}
}

func TestLibraries_ResyncIsQueued(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	added := api.add(jellyfin.URL)
	var library int64
	if err := api.w.owner.QueryRow(t.Context(), `insert into library (server_id, jellyfin_item_id, name)
		values ($1, 'a', 'Films') returning id`, added.ID).Scan(&library); err != nil {
		t.Fatal(err)
	}
	doc := spec(t)
	resync := func(id string) serverAnswer {
		t.Helper()
		path := "/api/v1/libraries/" + id + "/resync"
		got := api.w.request(request{method: http.MethodPost, path: path, cookies: api.cookies})
		conforms(t, doc, http.MethodPost, "/api/v1/libraries/{id}/resync", got)
		return api.call(http.MethodPost, path, nil)
	}

	again := resync(strconv.FormatInt(library, 10))
	none, text := resync("999999"), resync("films")

	var keys string
	err := api.w.owner.QueryRow(t.Context(), `select coalesce(string_agg(dedupe_key, ' '), '') from job where kind = 'catalogue'`).Scan(&keys)
	if err != nil || keys != "library:"+strconv.FormatInt(library, 10) {
		t.Errorf("%v %q", err, keys)
	}
	if again.status != http.StatusAccepted || !strings.Contains(again.text, `"queued":false`) ||
		none.status != http.StatusNotFound || text.status != http.StatusNotFound {
		t.Errorf("%d %s / %d / %d", again.status, again.text, none.status, text.status)
	}
}

func TestCatalogue_AmbiguousMatchesAreListedForAdministrators(t *testing.T) {
	api, jellyfin := newServerAPI(t), newStub(t)
	added := api.add(jellyfin.URL)
	if _, err := api.w.owner.Exec(t.Context(), `with item as (
			insert into media_item (server_id, jellyfin_item_id, kind, name, path, provider_ids, removed_at)
			select $1, v.id, 'Movie', 'film', v.path, '{"Tmdb":"5"}', v.removed
			from (values ('a', '/m/old.mkv', now()), ('b', '/m/b.mkv', null), ('c', '/m/c.mkv', null)) v(id, path, removed)
			returning id, jellyfin_item_id
		), viewer as (
			insert into jellyfin_user (server_id, jellyfin_user_id, name) values ($1, 'u', 'u') returning id
		)
		insert into play (server_id, user_id, media_item_id, jellyfin_item_id, title, started_at, last_observed_at, source)
		select $1, viewer.id, item.id, 'a', 'film', now(), now(), 'live' from item, viewer where item.jellyfin_item_id = 'a'`,
		added.ID); err != nil {
		t.Fatalf("seed: %v", err)
	}
	const path = "/api/v1/catalogue/ambiguous-matches"

	got := api.w.request(request{path: path, cookies: api.cookies})

	conforms(t, spec(t), http.MethodGet, path, got)
	if text := got.Body.String(); got.Code != http.StatusOK || !strings.Contains(text, `"/m/old.mkv"`) ||
		!strings.Contains(text, `"/m/c.mkv"`) || !strings.Contains(text, `"plays":1`) {
		t.Errorf("%d %s", got.Code, got.Body)
	}
}

func TestHistory_RegroupIsQueuedAsAJob(t *testing.T) {
	api := newServerAPI(t)
	const path = "/api/v1/maintenance/regroup"
	got := api.w.request(request{method: http.MethodPost, path: path, cookies: api.cookies})
	conforms(t, spec(t), http.MethodPost, path, got)

	again := api.call(http.MethodPost, path, nil)

	var kinds string
	err := api.w.owner.QueryRow(t.Context(), `select coalesce(string_agg(kind, ' '), '') from job`).Scan(&kinds)
	if err != nil || kinds != "history.regroup" || got.Code != http.StatusAccepted ||
		!strings.Contains(got.Body.String(), `"queued":true`) || !strings.Contains(again.text, `"queued":false`) {
		t.Errorf("%v %q %d %s %s", err, kinds, got.Code, got.Body, again.text)
	}
}
