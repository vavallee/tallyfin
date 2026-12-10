package jellyfin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

// everyCall makes each request the client knows, the websocket included.
func everyCall(ctx context.Context, c *jellyfin.Client) map[string]error {
	errs := map[string]error{}
	_, errs["public info"] = c.PublicInfo(ctx)
	_, errs["connection test"] = c.TestConnection(ctx)
	_, errs["info"] = c.Info(ctx)
	_, errs["configuration"] = c.Configuration(ctx)
	_, errs["network"] = c.Network(ctx)
	_, errs["sessions"] = c.Sessions(ctx)
	_, errs["users"] = c.Users(ctx)
	_, errs["libraries"] = c.Libraries(ctx)
	_, errs["items"] = c.Items(ctx, jellyfin.ItemsQuery{Limit: 2})
	_, errs["ancestors"] = c.Ancestors(ctx, fixture.ID(100), fixture.ID(1))
	_, errs["image"] = c.Image(ctx, fixture.ID(100), "Primary", "abc", 300, "")
	errs["stop"] = c.Stop(ctx, fixture.ID(5))
	errs["message"] = c.Message(ctx, fixture.ID(5), "Notice", "hello", 5*time.Second)
	subscription, err := c.Subscribe(ctx, time.Second)
	if errs["socket"] = err; err == nil {
		_, errs["event"] = subscription.Next(ctx)
		errs["close"] = subscription.Close()
	}
	return errs
}

func TestClient_SendsMediaBrowserHeaderNeverQueryKey(t *testing.T) {
	c, f, _ := setup(t, fake.Options{State: full()}, "")

	for name, err := range everyCall(within(t), c) {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	sockets := 0
	for _, r := range f.Requests() {
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, `MediaBrowser Client="tallyfin", Device="tallyfin", DeviceId="install-1", Version="1.2.3"`) ||
			!strings.Contains(header, `Token="`+fake.APIKey+`"`) {
			t.Errorf("%s: Authorization %q", r.Route, header)
		}
		query := strings.ToLower(r.Query.Encode())
		if strings.Contains(r.Path+query, fake.APIKey) || strings.Contains(query, "api_key") || strings.Contains(query, "apikey") {
			t.Errorf("%s puts the key in the URL: %s?%s", r.Route, r.Path, query)
		}
		if r.Route == "GET /socket" {
			sockets++
		}
	}
	if sockets != 1 || len(f.Requests()) < 14 {
		t.Errorf("%d websocket handshakes among %d requests", sockets, len(f.Requests()))
	}
}

func TestClient_401IsCredentialRejected(t *testing.T) {
	c, f, store := setup(t, fake.Options{State: full()}, "")
	f.Inject(fake.Fault{Kind: fake.Unauthorized})

	_, sessions := c.Sessions(within(t))
	expect(t, "sessions", sessions, upstream.CredentialRejected)
	_, socket := c.Subscribe(within(t), time.Second)
	expect(t, "socket", socket, upstream.CredentialRejected)
	if got, _ := store.LoadState(t.Context(), 1); got.Outcome != upstream.CredentialRejected {
		t.Errorf("state %q", got.Outcome)
	}
}

func TestClient_500IsUnavailable(t *testing.T) {
	c, f, _ := setup(t, fake.Options{State: full()}, "")
	f.Inject(fake.Fault{Kind: fake.ServerError})

	_, sessions := c.Sessions(within(t))
	expect(t, "sessions", sessions, upstream.Unavailable)
	_, public := c.PublicInfo(within(t))
	expect(t, "public info", public, upstream.Unavailable)
}

func TestClient_StartupPageIsServerUpgrading(t *testing.T) {
	c, f, _ := setup(t, fake.Options{State: full()}, "")
	f.Inject(fake.Fault{Kind: fake.StartupPage})

	_, public := c.PublicInfo(within(t))
	expect(t, "public info", public, upstream.ServerUpgrading)
	_, probe := c.TestConnection(within(t))
	expect(t, "connection test", probe, upstream.ServerUpgrading)
	_, sessions := c.Sessions(within(t))
	expect(t, "sessions", sessions, upstream.Unavailable)
}

func TestClient_FaultsAreTypedAndNeverAnEmptyAnswer(t *testing.T) {
	cases := map[string]struct {
		fault fake.Fault
		want  upstream.Outcome
	}{
		"dropped":  {fake.Fault{Kind: fake.Drop}, upstream.Unavailable},
		"redirect": {fake.Fault{Kind: fake.Redirect}, upstream.Invalid},
		"oversize": {fake.Fault{Kind: fake.Oversize, Bytes: 8192}, upstream.TooLarge},
	}
	for name, tc := range cases {
		c, f, _ := setup(t, fake.Options{State: full()}, `"body_cap":4096`)
		f.Inject(tc.fault)
		got, err := c.Sessions(within(t))
		expect(t, name, err, tc.want)
		if got != nil {
			t.Errorf("%s: returned sessions", name)
		}
	}
}

func TestClient_AnAnswerOfAnotherShapeIsInvalid(t *testing.T) {
	cases := map[string]string{"object": `{}`, "null": `null`, "entries without ids": `[{}]`, "text": `"no"`}
	for name, body := range cases {
		c, f, _ := setup(t, fake.Options{}, "")
		for _, route := range []string{"GET /Sessions", "GET /Users", "GET /Library/VirtualFolders", "GET /Items", "GET /System/Info/Public", "GET /System/Configuration"} {
			f.SetDocument(route, []byte(body))
		}
		_, sessions := c.Sessions(within(t))
		expect(t, name+" sessions", sessions, upstream.Invalid)
		_, users := c.Users(within(t))
		expect(t, name+" users", users, upstream.Invalid)
		_, libraries := c.Libraries(within(t))
		expect(t, name+" libraries", libraries, upstream.Invalid)
		_, items := c.Items(within(t), jellyfin.ItemsQuery{})
		expect(t, name+" items", items, upstream.Invalid)
		_, public := c.PublicInfo(within(t))
		expect(t, name+" public info", public, upstream.Invalid)
		_, thresholds := c.Configuration(within(t))
		expect(t, name+" configuration", thresholds, upstream.Invalid)
	}
}

func TestClient_DecodesWhatTheServerSays(t *testing.T) {
	c, _, _ := setup(t, fake.Options{State: full()}, "")
	ctx := within(t)

	public, errPublic := c.PublicInfo(ctx)
	thresholds, errConfig := c.Configuration(ctx)
	network, errNetwork := c.Network(ctx)
	sessions, errSessions := c.Sessions(ctx)
	users, errUsers := c.Users(ctx)
	libraries, errLibraries := c.Libraries(ctx)

	for _, err := range []error{errPublic, errConfig, errNetwork, errSessions, errUsers, errLibraries} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if public.Version != "12.4.0" || public.ID == "" || thresholds.MaxResumePct != 90 || len(network.LocalNetworkSubnets) != 1 {
		t.Errorf("server: %+v %+v %+v", public, thresholds, network)
	}
	if len(users) != 1 || !users[0].Policy.IsAdministrator || len(libraries) != 1 || libraries[0].CollectionType != "movies" {
		t.Errorf("users %+v libraries %+v", users, libraries)
	}
	checkSession(t, sessions)
}

func checkSession(t *testing.T, sessions []jellyfin.Session) {
	t.Helper()
	if len(sessions) != 1 {
		t.Fatalf("%d sessions", len(sessions))
	}
	s := sessions[0]
	if s.NowPlayingItem == nil || s.TranscodingInfo == nil || s.PlayState.PositionTicks != 600_000_000 ||
		s.PlayState.PlayMethod != "Transcode" || s.TranscodingInfo.HardwareAcceleration != "vaapi" ||
		s.LastPlaybackCheckIn.IsZero() || s.RemoteEndPoint != "192.0.2.10" || !json.Valid(s.Raw) ||
		!strings.Contains(string(s.Raw), "PlayableMediaTypes") {
		t.Errorf("session %+v", s)
	}
}

func TestClient_CataloguePagesAndRecentlyAdded(t *testing.T) {
	c, f, _ := setup(t, fake.Options{State: full()}, "")
	since := time.Date(2026, 5, 1, 12, 0, 0, 0, time.FixedZone("east", 7200))

	page, err := c.Items(within(t), jellyfin.ItemsQuery{Start: 1, Limit: 1, SavedSince: since})
	_, newest := c.Items(within(t), jellyfin.ItemsQuery{NewestCreated: true, Limit: 50})
	_, sessions := c.Sessions(within(t))

	if err != nil || newest != nil || sessions != nil || len(page) != 1 || page[0].Name != "synthetic movie 1" {
		t.Fatalf("%v %v %v %+v", err, newest, sessions, page)
	}
	sent := f.Requests()
	first, second := sent[0].Query, sent[1].Query
	if first.Get("startIndex") != "1" || first.Get("limit") != "1" || first.Get("recursive") != "true" ||
		first.Get("enableTotalRecordCount") != "false" || first.Get("minDateLastSaved") != "2026-05-01T10:00:00Z" ||
		first.Get("fields") == "" || first.Has("sortBy") || !typed(first) {
		t.Errorf("incremental query %v", first)
	}
	checkOtherQueries(t, second, sent[2].Query)
}

// typed reports a type filter, without which a real server's pages come back
// short before the end.
func typed(query url.Values) bool {
	kinds := strings.Split(query.Get("includeItemTypes"), ",")
	return slices.Contains(kinds, "Movie") && slices.Contains(kinds, "Audio") && !slices.Contains(kinds, "Folder")
}

func checkOtherQueries(t *testing.T, second, sessions url.Values) {
	t.Helper()
	if second.Get("sortBy") != "DateCreated" || second.Get("sortOrder") != "Descending" || second.Has("minDateLastSaved") ||
		sessions.Get("activeWithinSeconds") != "960" {
		t.Errorf("newest %v, sessions %v", second, sessions)
	}
}

func TestClient_ImageIsRevalidated(t *testing.T) {
	c, f, _ := setup(t, fake.Options{State: full()}, "")
	item := fixture.ID(100)

	first, err := c.Image(within(t), item, "Primary", "abc", 300, "")
	if first.LastModified == "" {
		t.Fatal("no validator", err)
	}
	again, errAgain := c.Image(within(t), item, "Primary", "abc", 300, first.LastModified)

	if err != nil || errAgain != nil || len(first.Body) == 0 || first.ContentType != "image/png" || first.NotModified ||
		!again.NotModified || len(again.Body) != 0 {
		t.Errorf("%v %v %+v %+v", err, errAgain, first, again)
	}
	if q := f.Requests()[0].Query; q.Get("tag") != "abc" || q.Get("maxWidth") != "300" {
		t.Errorf("query %v", q)
	}
}

func TestClient_CommandsCarryTheirBody(t *testing.T) {
	c, f, _ := setup(t, fake.Options{}, "")

	if err := c.Message(within(t), fixture.ID(5), "Notice", "hello", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(within(t), fixture.ID(5)); err != nil {
		t.Fatal(err)
	}

	sent := f.Requests()
	if sent[0].Path != "/Sessions/"+fixture.ID(5)+"/Message" || sent[0].Header.Get("Content-Type") != "application/json" ||
		string(sent[0].Body) != `{"Header":"Notice","Text":"hello","TimeoutMs":5000}` ||
		sent[1].Path != "/Sessions/"+fixture.ID(5)+"/Playing/Stop" {
		t.Errorf("%+v", sent)
	}
}

func TestClient_RefusesWhatIsNotAnIdentifier(t *testing.T) {
	c, f, _ := setup(t, fake.Options{}, "")
	ctx := within(t)

	for _, bad := range []string{"", "..", "a/b", fixture.ID(1) + "/Delete", "x?y=1", strings.Repeat("a", 200)} {
		_, ancestors := c.Ancestors(ctx, bad, fixture.ID(1))
		_, image := c.Image(ctx, bad, "Primary", "", 0, "")
		if ancestors == nil || image == nil || c.Stop(ctx, bad) == nil || c.Message(ctx, bad, "h", "t", 0) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := c.Image(ctx, fixture.ID(1), "../Users", "", 0, ""); err == nil {
		t.Error("an unknown image type was accepted")
	}
	if len(f.Requests()) != 0 {
		t.Errorf("%d requests sent", len(f.Requests()))
	}
}

// A server older than 10.11 would be accepted and then show no live activity:
// 10.10 sends an API key no session snapshots.
func TestClient_ConnectionTestRefusesAServerOlderThan1011(t *testing.T) {
	for version, refused := range map[fake.Version]bool{"10.10.7": true, "10.11.0": false, "12.4.0": false} {
		c, f, _ := setup(t, fake.Options{Version: version}, "")

		info, err := c.TestConnection(within(t))

		if errors.Is(err, jellyfin.ErrUnsupportedVersion) != refused || info.Version != string(version) {
			t.Errorf("%s: info %q, error %v, want refused = %v", version, info.Version, err, refused)
		}
		if sent := f.Count("GET /System/Info"); refused && sent != 0 {
			t.Errorf("%s: the key was used %d times", version, sent)
		}
	}
}

// Without a user, a real server's ancestors stop at the folder on disk, which
// is not the library (ROADMAP.md V10).
func TestClient_AncestorsAreAskedForAUser(t *testing.T) {
	c, f, _ := setup(t, fake.Options{State: full()}, "")

	_, err := c.Ancestors(within(t), fixture.ID(100), fixture.ID(1))
	_, bad := c.Ancestors(within(t), fixture.ID(100), "x&api_key=1")

	asked := f.Requests()
	if err != nil || bad == nil || len(asked) != 1 || asked[0].Query.Get("userId") != fixture.ID(1) {
		t.Errorf("%v %v %+v", err, bad, asked)
	}
}

func TestPing_ReadsPublicInformationPastAHold(t *testing.T) {
	c, f, _ := setup(t, fake.Options{State: full()}, "")
	f.Inject(fake.Fault{Kind: fake.Unavailable, Times: 1})
	expect(t, "sessions", second(c.Sessions(within(t))), upstream.Unavailable)

	if err := c.Ping(within(t)); err != nil {
		t.Errorf("Ping: %v", err)
	}
	f.Inject(fake.Fault{Kind: fake.StartupPage, Route: "GET /System/Info/Public"})
	expect(t, "ping", c.Ping(within(t)), upstream.ServerUpgrading)
}

func second[T any](_ T, err error) error { return err }

func TestIdentifiersAndImageKindsAreAClosedForm(t *testing.T) {
	if !jellyfin.IsIdentifier("0123456789abcdef0123456789abcdef") || jellyfin.IsIdentifier("../x") ||
		!jellyfin.IsImageKind("Logo") || jellyfin.IsImageKind("Chapter") {
		t.Error("what may go into a path is not as declared")
	}
}

// The catalogue is read library by library, oldest first so that what is added
// during a pass lands after what has been read.
func TestClient_ItemsOfOneLibraryOldestFirst(t *testing.T) {
	var asked url.Values
	api := &captured{body: `{"Items":[{"Id":"` + fixture.ID(1) + `","AlbumArtists":[{"Id":"` + fixture.ID(2) + `"}]}]}`, query: &asked}
	c := jellyfin.New(api, 1)

	items, err := c.Items(t.Context(), jellyfin.ItemsQuery{Parent: fixture.ID(10), OldestCreated: true, Limit: 200})
	_, refused := c.Items(t.Context(), jellyfin.ItemsQuery{Parent: "../Users"})

	if err != nil || asked.Get("parentId") != fixture.ID(10) || asked.Get("sortBy") != "DateCreated" ||
		asked.Get("sortOrder") != "Ascending" || len(items) != 1 || items[0].AlbumArtists[0].ID != fixture.ID(2) {
		t.Errorf("%v %v %+v", err, asked, items)
	}
	if refused == nil || api.calls != 1 {
		t.Errorf("a parent that is no identifier: %v, %d calls", refused, api.calls)
	}
}

// captured answers with one document and keeps what was asked.
type captured struct {
	jellyfin.API
	body  string
	query *url.Values
	calls int
}

func (a *captured) Do(_ context.Context, _ int64, req outbound.Request) (*outbound.Response, error) {
	a.calls++
	*a.query = req.Query
	return &outbound.Response{Status: 200}, req.Parse([]byte(a.body))
}
