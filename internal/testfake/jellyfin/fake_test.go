package jellyfinfake_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

func authorization(token string) string {
	return `MediaBrowser Client="tallyfin", Device="tallyfin", DeviceId="d", Version="1", Token="` + token + `"`
}

func movie() *fake.Item {
	return &fake.Item{ID: fixture.ID(100), Name: "synthetic movie 1", Type: "Movie", Runtime: time.Hour}
}

func session(n int, position time.Duration) fake.Session {
	return fake.Session{
		UserID: fixture.ID(uint64(n)), User: fixture.UserName(n), //nolint:gosec // G115: a small test number
		Client: "Jellyfin Web", Device: "synthetic device 1",
		DeviceID: fixture.ID(200), Address: "192.0.2.10", Item: movie(), Position: position,
	}
}

func start(t *testing.T, opts fake.Options) *fake.Fake {
	t.Helper()
	f := fake.New(opts)
	t.Cleanup(f.Close)
	return f
}

type answer struct {
	status int
	header http.Header
	body   string
}

// call sends a request without following redirects.
func call(t *testing.T, f *fake.Fake, method, path, token, body string) (answer, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, f.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", authorization(token))
	transport := &http.Transport{} //nolint:forbidigo // a test of the server itself
	defer transport.CloseIdleConnections()
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return answer{resp.StatusCode, resp.Header, string(got)}, err
}

func get(t *testing.T, f *fake.Fake, path string) answer {
	t.Helper()
	got, err := call(t, f, http.MethodGet, path, fake.APIKey, "")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

type socket struct {
	t    *testing.T
	conn *websocket.Conn
}

func dial(t *testing.T, f *fake.Fake, token string) (socket, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, f.URL()+"/socket", &websocket.DialOptions{ //nolint:bodyclose // closed by the library
		HTTPHeader: http.Header{"Authorization": {authorization(token)}},
	})
	if err != nil {
		return socket{}, err
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return socket{t, conn}, nil
}

func (s socket) send(message string) {
	s.t.Helper()
	if err := s.conn.Write(s.t.Context(), websocket.MessageText, []byte(message)); err != nil {
		s.t.Fatal(err)
	}
}

// read returns the next message, or "" if none comes within wait.
func (s socket) read(wait time.Duration) string {
	ctx, cancel := context.WithTimeout(s.t.Context(), wait)
	defer cancel()
	_, data, err := s.conn.Read(ctx)
	if err != nil {
		return ""
	}
	return string(data)
}

func subscribe(t *testing.T, f *fake.Fake) socket {
	t.Helper()
	s, err := dial(t, f, fake.APIKey)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.read(5 * time.Second); !strings.Contains(got, `"ForceKeepAlive"`) {
		t.Fatalf("first message %q", got)
	}
	s.send(`{"MessageType":"SessionsStart","Data":"0,5000"}`)
	if got := s.read(5 * time.Second); !strings.Contains(got, `"Sessions"`) {
		t.Fatalf("after SessionsStart %q", got)
	}
	return s
}

type played struct {
	ID        string `json:"Id"`
	UserName  string
	PlayState struct {
		PositionTicks int64
		IsPaused      bool
		PlayMethod    string
	}
	NowPlayingItem  *struct{ Name string }
	TranscodingInfo *struct{ HardwareAccelerationType string }
}

func sessions(t *testing.T, body string) []played {
	t.Helper()
	var got []played
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return got
}

func TestFake_ScriptedTimelineReplaysInOrder(t *testing.T) {
	f := start(t, fake.Options{})
	ws := subscribe(t, f)
	paused := session(0, 20*time.Second)
	paused.Paused = true
	f.Script(
		fake.Step{At: 0, State: fake.State{Sessions: []fake.Session{session(0, time.Second)}}},
		fake.Step{At: 20 * time.Second, State: fake.State{Sessions: []fake.Session{paused}}},
		fake.Step{At: 25 * time.Second, State: fake.State{Sessions: []fake.Session{}}},
		fake.Step{At: 30 * time.Second, Message: []byte(`{"MessageType":"ServerRestarting"}`)},
	)

	var seen []string
	for {
		at, more, err := f.Advance(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
		pushed := ws.read(5 * time.Second)
		var message struct {
			MessageType string
			Data        json.RawMessage
		}
		if err := json.Unmarshal([]byte(pushed), &message); err != nil {
			t.Fatalf("%v: %q", err, pushed)
		}
		line := at.String() + " " + message.MessageType
		if message.Data != nil {
			now := sessions(t, string(message.Data))
			polled := sessions(t, get(t, f, "/Sessions").body)
			if len(now) != len(polled) {
				t.Errorf("poll %v, push %v", polled, now)
			}
			for _, s := range now {
				line += " " + s.UserName + " " + strconv.FormatInt(s.PlayState.PositionTicks, 10) +
					" " + strconv.FormatBool(s.PlayState.IsPaused)
			}
		}
		seen = append(seen, line)
	}

	want := []string{
		"0s Sessions " + fixture.UserName(0) + " 10000000 false",
		"20s Sessions " + fixture.UserName(0) + " 200000000 true",
		"25s Sessions",
		"30s ServerRestarting",
	}
	if !slices.Equal(seen, want) {
		t.Errorf("seen %q\nwant %q", seen, want)
	}
}

func TestFake_CountsRequestsPerEndpoint(t *testing.T) {
	f := start(t, fake.Options{})

	get(t, f, "/Sessions?activeWithinSeconds=960")
	get(t, f, "/Sessions")
	get(t, f, "/Items/"+fixture.ID(1)+"/Ancestors")
	get(t, f, "/Items/"+fixture.ID(2)+"/Ancestors")
	get(t, f, "/nothing")
	first := f.Requests()[0]

	if f.Count("GET /Sessions") != 2 || f.Count("GET /Items/{id}/Ancestors") != 2 || f.Count("GET /Users") != 0 ||
		len(f.Requests()) != 5 || first.Query.Get("activeWithinSeconds") != "960" ||
		first.Header.Get("Authorization") != authorization(fake.APIKey) {
		t.Errorf("%d requests: %+v", len(f.Requests()), f.Requests())
	}
}

// Only the MediaBrowser header is accepted, as on a current server with legacy
// authorisation off.
func TestFake_RefusesOtherCredentials(t *testing.T) {
	f := start(t, fake.Options{})

	wrong, err := call(t, f, http.MethodGet, "/Sessions", "wrong", "")
	queried, queryErr := call(t, f, http.MethodGet, "/Sessions?api_key="+fake.APIKey, "", "")
	public, publicErr := call(t, f, http.MethodGet, "/System/Info/Public", "", "")
	_, dialErr := dial(t, f, "wrong")

	if err != nil || queryErr != nil || publicErr != nil || wrong.status != 401 || queried.status != 401 ||
		public.status != 200 || dialErr == nil {
		t.Errorf("%d %d %d %v", wrong.status, queried.status, public.status, dialErr)
	}
}

func TestFake_KeepAliveIsAnswered(t *testing.T) {
	f := start(t, fake.Options{})
	ws := subscribe(t, f)

	ws.send(`{"MessageType":"KeepAlive"}`)
	got := ws.read(5 * time.Second)

	if !strings.Contains(got, `"KeepAlive"`) || len(f.Received()) != 2 {
		t.Errorf("%q, received %q", got, f.Received())
	}
}

func TestFake_HTTPFaults(t *testing.T) {
	f := start(t, fake.Options{})
	for _, c := range []struct {
		fault  fake.Fault
		status int
		check  func(answer) bool
	}{
		{fake.Fault{Kind: fake.Unauthorized}, 401, nil},
		{fake.Fault{Kind: fake.Unavailable}, 503, nil},
		{fake.Fault{Kind: fake.Oversize, Bytes: 1 << 20}, 200, func(a answer) bool { return len(a.body) >= 1<<20 }},
		{fake.Fault{Kind: fake.Redirect}, 302, func(a answer) bool { return a.header.Get("Location") == fake.RefusedAddress }},
		{fake.Fault{Kind: fake.StartupPage}, 503, func(a answer) bool {
			return strings.HasPrefix(a.header.Get("Content-Type"), "text/html") && !json.Valid([]byte(a.body))
		}},
	} {
		f.Clear()
		c.fault.Times = 1
		f.Inject(c.fault)

		got := get(t, f, "/Sessions")
		after := get(t, f, "/Sessions")

		if got.status != c.status || c.check != nil && !c.check(got) || after.status != 200 {
			t.Errorf("%s: %d then %d", c.fault.Kind, got.status, after.status)
		}
	}
}

func TestFake_DropAndRouteScopedFault(t *testing.T) {
	f := start(t, fake.Options{})
	ws := subscribe(t, f)
	f.Inject(fake.Fault{Kind: fake.Drop, Route: "GET /Users"})

	_, dropped := call(t, f, http.MethodGet, "/Users", fake.APIKey, "")
	other := get(t, f, "/Sessions")
	f.Clear()
	f.Inject(fake.Fault{Kind: fake.Drop, Route: "GET /socket"})
	_, _, readErr := ws.conn.Read(t.Context())

	if dropped == nil || other.status != 200 || readErr == nil {
		t.Errorf("drop %v, other %d, socket %v", dropped, other.status, readErr)
	}
}

func TestFake_SilentSocketStaysOpenAndSaysNothing(t *testing.T) {
	f := start(t, fake.Options{})
	ws := subscribe(t, f)
	f.Inject(fake.Fault{Kind: fake.Silence})

	ws.send(`{"MessageType":"KeepAlive"}`)
	if err := f.Set(t.Context(), fake.State{Sessions: []fake.Session{session(0, 0)}}); err != nil {
		t.Fatal(err)
	}
	got := ws.read(200 * time.Millisecond)

	if got != "" {
		t.Errorf("said %q", got)
	}
}

func TestFake_ShapesPerVersion(t *testing.T) {
	ids := map[fake.Version]string{}
	for _, version := range []fake.Version{fake.V1011, fake.V12} {
		transcoding := session(0, 0)
		transcoding.Transcoding = true
		f := start(t, fake.Options{Version: version, State: fake.State{Sessions: []fake.Session{transcoding, session(1, 0)}}})

		info := get(t, f, "/System/Info/Public").body
		body := get(t, f, "/Sessions").body
		got := sessions(t, body)

		if !strings.Contains(info, `"Version":"`+string(version)+`"`) {
			t.Errorf("%s info %s", version, info)
		}
		if full := strings.Contains(body, "NowPlayingQueueFullItems"); full != (version != fake.V12) {
			t.Errorf("%s: NowPlayingQueueFullItems present = %v", version, full)
		}
		if got[0].PlayState.PlayMethod != "Transcode" || got[0].TranscodingInfo == nil ||
			got[0].TranscodingInfo.HardwareAccelerationType != "vaapi" || got[1].TranscodingInfo != nil {
			t.Errorf("%s: %s", version, body)
		}
		// Both sessions share a client and device; only 12.x tells their users apart.
		if same := got[0].ID == got[1].ID; same != (version != fake.V12) {
			t.Errorf("%s: session ids %s and %s", version, got[0].ID, got[1].ID)
		}
		ids[version] = got[0].ID
	}
}

func TestFake_UsersItemsAndPaging(t *testing.T) {
	var items []fake.Item
	for i := range 5 {
		items = append(items, fake.Item{ID: fixture.ID(uint64(i + 1)), Name: "synthetic movie " + strconv.Itoa(i), Type: "Movie"})
	}
	f := start(t, fake.Options{State: fake.State{
		Items: items, Users: []fake.User{{ID: fixture.ID(1), Name: fixture.UserName(0), Admin: true}},
		Libraries: []fake.Library{{ID: fixture.ID(2), Name: "synthetic library 1", CollectionType: "movies", Locations: []string{"/media/synthetic-1"}}},
	}})

	page := get(t, f, "/Items?startIndex=3&limit=10").body
	users := get(t, f, "/Users").body
	libraries := get(t, f, "/Library/VirtualFolders").body

	if strings.Count(page, `"Type":"Movie"`) != 2 || !strings.Contains(page, `"TotalRecordCount":5`) ||
		!strings.Contains(users, `"IsAdministrator":true`) || strings.Contains(users, `"Password":`) ||
		!strings.Contains(libraries, `"CollectionType":"movies"`) {
		t.Errorf("%s\n%s\n%s", page, users, libraries)
	}
}

func TestFake_SignInByNameAndByQuickConnect(t *testing.T) {
	f := start(t, fake.Options{State: fake.State{Users: []fake.User{{ID: fixture.ID(1), Name: fixture.UserName(0), Password: "synthetic"}}}})
	post := func(path, token, body string) answer {
		got, err := call(t, f, http.MethodPost, path, token, body)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	var signed struct{ AccessToken string }
	var quick struct{ Secret, Code string }

	wrong := post("/Users/AuthenticateByName", "", `{"Username":"`+fixture.UserName(0)+`","Pw":"no"}`)
	right := post("/Users/AuthenticateByName", "", `{"Username":"`+fixture.UserName(0)+`","Pw":"synthetic"}`)
	_ = json.Unmarshal([]byte(right.body), &signed)
	out := post("/Sessions/Logout", signed.AccessToken, "")
	again := post("/Sessions/Logout", signed.AccessToken, "")

	_ = json.Unmarshal([]byte(post("/QuickConnect/Initiate", "", "").body), &quick)
	before := get(t, f, "/QuickConnect/Connect?secret="+quick.Secret).body
	early := post("/Users/AuthenticateWithQuickConnect", "", `{"Secret":"`+quick.Secret+`"}`)
	approved := f.Approve(quick.Code, fixture.ID(1))
	after := get(t, f, "/QuickConnect/Connect?secret="+quick.Secret).body
	done := post("/Users/AuthenticateWithQuickConnect", "", `{"Secret":"`+quick.Secret+`"}`)

	if wrong.status != 401 || right.status != 200 || signed.AccessToken == "" || out.status != 204 || again.status != 401 {
		t.Errorf("by name: %d %d %d %d", wrong.status, right.status, out.status, again.status)
	}
	if !strings.Contains(before, `"Authenticated":false`) || early.status != 401 || !approved ||
		!strings.Contains(after, `"Authenticated":true`) || done.status != 200 || !strings.Contains(done.body, "AccessToken") {
		t.Errorf("quick connect: %s %d %v %s %d", before, early.status, approved, after, done.status)
	}
}

func TestFake_StopAndMessage(t *testing.T) {
	f := start(t, fake.Options{})

	stop, err := call(t, f, http.MethodPost, "/Sessions/"+fixture.ID(1)+"/Playing/Stop", fake.APIKey, "")
	message, messageErr := call(t, f, http.MethodPost, "/Sessions/"+fixture.ID(1)+"/Message", fake.APIKey, `{"Text":"x"}`)

	if err != nil || messageErr != nil || stop.status != 204 || message.status != 204 ||
		f.Count("POST /Sessions/{id}/Playing/Stop") != 1 || f.Count("POST /Sessions/{id}/Message") != 1 {
		t.Errorf("%d %d", stop.status, message.status)
	}
}

// What the fake serves obeys the same rules as a committed fixture, and a
// replayed recording is served as it is.
func TestFake_DocumentsPassTheScannerAndCanBeReplaced(t *testing.T) {
	transcoding := session(0, time.Minute)
	transcoding.Transcoding = true
	state := fake.State{
		Sessions:  []fake.Session{transcoding},
		Users:     []fake.User{{ID: fixture.ID(1), Name: fixture.UserName(0)}},
		Items:     []fake.Item{*movie()},
		Libraries: []fake.Library{{ID: fixture.ID(2), Name: "synthetic library 1", Locations: []string{"/media/synthetic-1"}}},
	}
	for _, version := range []fake.Version{fake.V1011, fake.V12} {
		f := start(t, fake.Options{Version: version, State: state})
		for _, route := range []string{
			"GET /System/Info/Public", "GET /System/Info", "GET /System/Configuration", "GET /System/Configuration/network",
			"GET /Sessions", "GET /Users", "GET /Library/VirtualFolders", "GET /Items", "GET /Items/{id}/Ancestors",
			"GET /System/ActivityLog/Entries",
		} {
			document, err := f.Document(route)
			if found := fixture.ScanDocument(route, document); err != nil || len(document) == 0 || len(found) != 0 {
				t.Errorf("%s %s: %v %v %s", version, route, err, found, document)
			}
		}
		f.SetDocument("GET /Sessions", []byte(`[]`))
		if got := get(t, f, "/Sessions").body; got != `[]` {
			t.Errorf("replayed %q", got)
		}
	}
}

func TestFake_WaitForSubscribers(t *testing.T) {
	f := start(t, fake.Options{})
	expired, cancel := context.WithCancel(t.Context())
	cancel()
	none := f.WaitForSubscribers(expired, 1)
	waited := make(chan error, 1)
	go func() { waited <- f.WaitForSubscribers(t.Context(), 1) }()

	subscribe(t, f)

	select {
	case err := <-waited:
		if err != nil || none == nil {
			t.Errorf("%v, without a subscriber %v", err, none)
		}
	case <-time.After(5 * time.Second):
		t.Error("still waiting")
	}
}

func TestFake_ImagesServerErrorsAndBodies(t *testing.T) {
	f := start(t, fake.Options{})
	path := "/Items/" + fixture.ID(100) + "/Images/Primary"

	first := get(t, f, path)
	again, err := call(t, f, http.MethodPost, "/Sessions/"+fixture.ID(1)+"/Message", fake.APIKey, `{"Text":"hello"}`)
	f.Inject(fake.Fault{Kind: fake.ServerError, Times: 1})
	failed := get(t, f, "/Sessions")

	sent := f.Requests()[1].Body
	if err != nil || first.status != http.StatusOK || first.header.Get("Last-Modified") == "" ||
		first.header.Get("Content-Type") != "image/png" || again.status != http.StatusNoContent ||
		string(sent) != `{"Text":"hello"}` || failed.status != http.StatusInternalServerError {
		t.Errorf("%v %+v %d %q %d", err, first, again.status, sent, failed.status)
	}
}

func TestFake_ARecordedAnswerIsServedAndPushed(t *testing.T) {
	f := start(t, fake.Options{})
	ws := subscribe(t, f)
	recorded := `[{"Id":"recorded-session","PlayState":{"PositionTicks":7}}]`
	f.Script(fake.Step{At: time.Second, Recorded: []byte(recorded)})

	if _, _, err := f.Advance(t.Context()); err != nil {
		t.Fatal(err)
	}

	pushed, polled := ws.read(5*time.Second), get(t, f, "/Sessions").body
	if !strings.Contains(pushed, "recorded-session") || !strings.Contains(string(polled), "recorded-session") {
		t.Errorf("pushed %q, polled %q", pushed, polled)
	}
}

// A catalogue sync asks for one library, in order of creation, and for what was
// saved since. 10.11 ignores the last for an API key.
func TestFake_ItemsFilterByLibrarySaveDateAndOrder(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	items := []fake.Item{
		{ID: fixture.ID(100), Name: "late", Type: "Movie", Library: fixture.ID(10), Created: day(3), Saved: day(3)},
		{ID: fixture.ID(101), Name: "early", Type: "Movie", Library: fixture.ID(10), Created: day(1), Saved: day(1)},
		{ID: fixture.ID(102), Name: "elsewhere", Type: "Movie", Library: fixture.ID(11), Created: day(2), Saved: day(2)},
	}
	library := "/Items?parentId=" + fixture.ID(10)
	for version, filtered := range map[fake.Version]bool{fake.V1011: false, fake.V12: true} {
		f := fake.New(fake.Options{Version: version, State: fake.State{Items: items}})
		t.Cleanup(f.Close)

		oldest := get(t, f, library+"&sortBy=DateCreated").body
		newest := get(t, f, library+"&sortBy=DateCreated&sortOrder=Descending").body
		since := get(t, f, library+"&minDateLastSaved=2026-01-02T00:00:00Z").body

		if strings.Contains(oldest, "elsewhere") || strings.Index(oldest, "early") > strings.Index(oldest, "late") ||
			strings.Index(newest, "late") > strings.Index(newest, "early") {
			t.Errorf("%s: %s\n%s", version, oldest, newest)
		}
		if strings.Contains(since, "early") == filtered || !strings.Contains(since, "late") {
			t.Errorf("%s since: %s", version, since)
		}
	}
}
