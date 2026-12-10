package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/live"
	"github.com/vavallee/tallyfin/internal/web"
)

// activityPort stands in for the ingest service.
type activityPort struct {
	mu      sync.Mutex
	open    []ingest.Activity
	stopped []string
	messag  []string
	stopErr error
	closed  map[int64]int
}

func (a *activityPort) Activity() []ingest.Activity {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]ingest.Activity(nil), a.open...)
}

func (a *activityPort) Stop(_ context.Context, id, message string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopErr != nil {
		return a.stopErr
	}
	a.stopped, a.messag = append(a.stopped, id), append(a.messag, message)
	return nil
}

func (a *activityPort) CloseOpen(_ context.Context, server int64) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if n, held := a.closed[server]; held {
		return n, nil
	}
	return 0, ingest.ErrNotHeld
}

// linked says which Jellyfin users each account may see.
type linked struct {
	mu     sync.Mutex
	by     map[int64]map[int64]map[string]bool
	played map[string]bool // by "account/server/item"
}

func (l *linked) Played(_ context.Context, account, server int64, item string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.played[fmt.Sprintf("%d/%d/%s", account, server, item)], nil
}

func (l *linked) allow(account, server int64, item string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.played[fmt.Sprintf("%d/%d/%s", account, server, item)] = true
}

func (l *linked) Linked(_ context.Context, account int64) (map[int64]map[string]bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.by[account], nil
}

func (l *linked) set(account int64, users map[int64]map[string]bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.by[account] = users
}

func activity(server int64, id, user, item string) ingest.Activity {
	return ingest.Activity{Server: server, Play: play.Instance{
		ID: id, UserID: user, ItemID: item, StartedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		RemoteAddress: "203.0.113.9", Network: play.WAN,
	}, Description: ingest.Description{UserName: "name of " + user, Title: "Title of " + item}}
}

// live world: an activity port, a broker, and links for the account of "user".
type liveWorld struct {
	*world
	port   *activityPort
	broker *live.Broker
	links  *linked
}

func newLiveWorld(t *testing.T, revalidate time.Duration) *liveWorld {
	t.Helper()
	l := &liveWorld{
		port:   &activityPort{open: []ingest.Activity{activity(1, "p-a", "a", "i1"), activity(1, "p-b", "b", "i2")}, closed: map[int64]int{1: 2}},
		broker: live.New(64, 64), links: &linked{by: map[int64]map[int64]map[string]bool{}},
	}
	d := deps()
	d.Activity, d.Broker, d.Links, d.Revalidate = l.port, l.broker, l.links, revalidate
	l.world = newWorld(t, d)
	l.links.set(l.ids["user"], map[int64]map[string]bool{1: {"a": true}})
	return l
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("%v in %q", err, body)
	}
	return v
}

type activityList struct {
	Items []struct {
		ID, UserID, UserName, ItemID, Title, Network string
		ServerID                                     int64
		RemoteAddress                                string
		StopRequested                                *time.Time
	} `json:"items"`
}

func TestActivity_AdminAndViewerSeeEveryPlay(t *testing.T) {
	w := newLiveWorld(t, 0)

	for _, who := range []string{"admin", "viewer"} {
		got := w.as(who, http.MethodGet, "/api/v1/activity")
		list := decode[activityList](t, got.Body.String())

		conforms(t, spec(t), http.MethodGet, "/api/v1/activity", got)
		if got.Code != http.StatusOK || len(list.Items) != 2 || list.Items[0].ID != "p-a" || list.Items[0].Title != "Title of i1" ||
			list.Items[0].UserName != "name of a" || list.Items[0].Network != "wan" || list.Items[0].ServerID != 1 {
			t.Errorf("%s: %d %s", who, got.Code, got.Body)
		}
		if !strings.Contains(got.Body.String(), `"address":"203.0.113.9"`) {
			t.Errorf("%s was not shown the viewer's address", who)
		}
	}
}

func TestActivity_UserSeesOnlyTheirLinkedUsersPlays(t *testing.T) {
	w := newLiveWorld(t, 0)

	got := w.as("user", http.MethodGet, "/api/v1/activity")
	list := decode[activityList](t, got.Body.String())

	if got.Code != http.StatusOK || len(list.Items) != 1 || list.Items[0].ID != "p-a" || strings.Contains(got.Body.String(), "p-b") {
		t.Errorf("%d %s", got.Code, got.Body)
	}
	w.links.set(w.ids["user"], nil)
	if got := w.as("user", http.MethodGet, "/api/v1/activity"); strings.Contains(got.Body.String(), "p-") {
		t.Errorf("an account with no link was shown %s", got.Body)
	}
}

func TestActivity_TokenNeedsTheScope(t *testing.T) {
	w := newLiveWorld(t, 0)

	if got := w.as("token activity:read", http.MethodGet, "/api/v1/activity"); got.Code != http.StatusOK {
		t.Errorf("with the scope: %d", got.Code)
	}
	if got := w.as("token history:read", http.MethodGet, "/api/v1/activity"); got.Code != http.StatusForbidden {
		t.Errorf("with another scope: %d", got.Code)
	}
	if got := w.as("anonymous", http.MethodGet, "/api/v1/activity"); got.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", got.Code)
	}
}

// stream is an open connection to /api/v1/events.
type stream struct {
	lines chan string
	body  interface{ Close() error }
	done  chan struct{}
}

func (w *liveWorld) connect(t *testing.T, header map[string]string, cookies ...*http.Cookie) (*stream, int) {
	t.Helper()
	server := httptest.NewServer(w.router)
	t.Cleanup(server.Close)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "stats.example"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	s := &stream{lines: make(chan string, 256), body: resp.Body, done: make(chan struct{})}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		return s, resp.StatusCode
	}
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("Content-Type = %q", got)
	}
	go func() {
		defer close(s.done)
		defer close(s.lines)
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			s.lines <- scanner.Text()
		}
	}()
	return s, resp.StatusCode
}

// event is one received event.
type event struct{ ID, Type, Data string }

// next reads one event, skipping comments, or fails after two seconds.
func (s *stream) next(t *testing.T) (event, bool) {
	t.Helper()
	var e event
	timeout := time.After(2 * time.Second)
	for {
		select {
		case line, open := <-s.lines:
			switch {
			case !open:
				return e, false
			case line == "" && e.Type != "":
				return e, true
			case strings.HasPrefix(line, "id: "):
				e.ID = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				e.Type = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				e.Data = strings.TrimPrefix(line, "data: ")
			}
		case <-timeout:
			t.Fatalf("no event; had %+v", e)
		}
	}
}

// silent reports that nothing but comments arrives for a moment.
func (s *stream) silent(t *testing.T) {
	t.Helper()
	select {
	case line, open := <-s.lines:
		if open && !strings.HasPrefix(line, ":") && !strings.HasPrefix(line, "retry:") && line != "" {
			t.Errorf("received %q", line)
		}
	case <-time.After(100 * time.Millisecond):
	}
}

func (w *liveWorld) publish(server int64, user, id, kind string) live.Position {
	return w.broker.Publish(live.Event{Type: kind, Server: server, User: user, Play: id,
		Data: activity(server, id, user, "i")})
}

func TestSSE_DeliversEventsAsEventStream(t *testing.T) {
	w := newLiveWorld(t, 0)
	s, status := w.connect(t, nil, w.signedIn("admin")...)
	w.publish(1, "a", "p-a", ingest.EventOpened)

	got, ok := s.next(t)

	var body struct {
		Type string
		Play struct{ ID, Title string }
	}
	if status != http.StatusOK || !ok || got.Type != ingest.EventOpened || got.ID == "" {
		t.Fatalf("%d %+v", status, got)
	}
	body = decode[struct {
		Type string
		Play struct{ ID, Title string }
	}](t, got.Data)
	if body.Play.ID != "p-a" || body.Play.Title != "Title of i" || !strings.Contains(got.Data, "203.0.113.9") {
		t.Errorf("%s", got.Data)
	}
}

// ROADMAP M1.9: a principal without access to a play receives nothing for it.
func TestSSE_EventFilteredByScope(t *testing.T) {
	w := newLiveWorld(t, 0)
	s, _ := w.connect(t, nil, w.signedIn("user")...)

	w.publish(1, "b", "p-b", ingest.EventOpened)  // another user's
	w.publish(2, "a", "p-x", ingest.EventOpened)  // the linked user's id, on another server
	w.publish(1, "", "p-n", ingest.EventUpdated)  // no one's
	w.publish(1, "a", "p-a", ingest.EventUpdated) // theirs

	got, _ := s.next(t)
	if got.Type != ingest.EventUpdated || !strings.Contains(got.Data, "p-a") || strings.Contains(got.Data, "p-b") ||
		strings.Contains(got.Data, "203.0.113.9") { // nor an address, for this role
		t.Errorf("%+v", got)
	}
	s.silent(t)
}

func TestSSE_ViewerAndAdminReceiveEverything(t *testing.T) {
	w := newLiveWorld(t, 0)
	s, _ := w.connect(t, nil, w.signedIn("viewer")...)

	w.publish(1, "b", "p-b", ingest.EventOpened)

	if got, _ := s.next(t); !strings.Contains(got.Data, "p-b") {
		t.Errorf("%+v", got)
	}
}

func TestSSE_ResumeFromLastEventID(t *testing.T) {
	w := newLiveWorld(t, 0)
	first := w.publish(1, "a", "p-a", ingest.EventOpened)
	w.publish(1, "b", "p-b", ingest.EventOpened) // not this account's
	w.publish(1, "a", "p-a", ingest.EventClosed)

	s, _ := w.connect(t, map[string]string{"Last-Event-ID": first.String()}, w.signedIn("user")...)
	w.publish(1, "a", "p-a2", ingest.EventOpened)

	one, _ := s.next(t)
	two, _ := s.next(t)
	if one.Type != ingest.EventClosed || two.Type != ingest.EventOpened || !strings.Contains(two.Data, "p-a2") || one.ID == two.ID {
		t.Errorf("%+v %+v", one, two)
	}
}

func TestSSE_ResumeFromAnIDNotKnownAsksForResync(t *testing.T) {
	w := newLiveWorld(t, 0)
	w.publish(1, "a", "p-a", ingest.EventOpened)

	for _, id := range []string{"garbage", "1-1", "ffff-99"} {
		s, _ := w.connect(t, map[string]string{"Last-Event-ID": id}, w.signedIn("admin")...)
		if got, _ := s.next(t); got.Type != live.Resync {
			t.Errorf("%q: %+v", id, got)
		}
	}
}

func TestSSE_Refuses(t *testing.T) {
	w := newLiveWorld(t, 0)

	if _, status := w.connect(t, nil); status != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", status)
	}
	if _, status := w.connect(t, bearer(w.tokenFor("token history:read"))); status != http.StatusForbidden {
		t.Errorf("a token with another scope: %d", status)
	}
	if _, status := w.connect(t, bearer(w.tokenFor("token activity:read"))); status != http.StatusOK {
		t.Errorf("a token with the scope: %d", status)
	}
	if _, status := w.connect(t, map[string]string{}, &http.Cookie{Name: "tallyfin_session", Value: "forged"}); status != http.StatusUnauthorized {
		t.Errorf("a forged session: %d", status)
	}
}

// The legacy stream outlived the session that opened it.
func TestSSE_RevokedSessionDisconnected(t *testing.T) {
	w := newLiveWorld(t, 20*time.Millisecond)
	cookies := w.signedIn("admin")
	s, _ := w.connect(t, nil, cookies...)
	w.publish(1, "a", "p-a", ingest.EventOpened)
	if _, ok := s.next(t); !ok {
		t.Fatal("no event before the sign-out")
	}

	out := w.request(request{method: http.MethodPost, path: "/api/v1/auth/sign-out", cookies: cookies})
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatalf("the stream went on after the sign-out (%d)", out.Code)
	}
}

func TestSSE_RevokedTokenDisconnected(t *testing.T) {
	w := newLiveWorld(t, 20*time.Millisecond)
	text, token := w.mint(w.ids["admin"], "watching", "activity:read")
	s, _ := w.connect(t, bearer(text))

	if err := w.deps.Auth.RevokeToken(t.Context(), w.ids["admin"], token.ID); err != nil {
		t.Fatal(err)
	}

	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream went on after the token was revoked")
	}
}

// A demotion applies at once to what is sent, without a new connection.
func TestSSE_ChangeOfLinksAppliesToTheOpenStream(t *testing.T) {
	w := newLiveWorld(t, 20*time.Millisecond)
	s, _ := w.connect(t, nil, w.signedIn("user")...)
	w.links.set(w.ids["user"], map[int64]map[string]bool{1: {"b": true}})
	time.Sleep(100 * time.Millisecond)

	w.publish(1, "a", "p-a", ingest.EventUpdated)
	w.publish(1, "b", "p-b", ingest.EventUpdated)

	if got, _ := s.next(t); !strings.Contains(got.Data, "p-b") {
		t.Errorf("%+v", got)
	}
}

type stopped struct {
	Status string `json:"status"`
}

// S §3.2: Jellyfin answers 204 whether or not the client obeys, so the answer
// is that a stop was requested, never that the play stopped.
func TestStop_204FromJellyfinReportedAsRequestedNotStopped(t *testing.T) {
	w := newLiveWorld(t, 0)

	got := w.request(request{method: http.MethodPost, path: "/api/v1/activity/p-a/stop", cookies: w.signedIn("admin"), body: `{"message":"bedtime"}`})

	if got.Code != http.StatusAccepted || decode[stopped](t, got.Body.String()).Status != "stop_requested" ||
		len(w.port.stopped) != 1 || w.port.stopped[0] != "p-a" || w.port.messag[0] != "bedtime" {
		t.Errorf("%d %s %v", got.Code, got.Body, w.port.stopped)
	}
}

func TestStop_MessageIsOptionalAndBounded(t *testing.T) {
	w := newLiveWorld(t, 0)
	admin := w.signedIn("admin")

	none := w.request(request{method: http.MethodPost, path: "/api/v1/activity/p-a/stop", cookies: admin})
	long := w.request(request{method: http.MethodPost, path: "/api/v1/activity/p-a/stop", cookies: admin,
		body: `{"message":"` + strings.Repeat("x", 501) + `"}`})
	unknown := w.request(request{method: http.MethodPost, path: "/api/v1/activity/p-a/stop", cookies: admin, body: `{"other":1}`})

	if none.Code != http.StatusAccepted || long.Code != http.StatusBadRequest || unknown.Code != http.StatusBadRequest {
		t.Errorf("none %d, long %d, unknown field %d", none.Code, long.Code, unknown.Code)
	}
}

func TestStop_AnswersForAPlayThatIsGoneAndAClientThatCannotBeReached(t *testing.T) {
	w := newLiveWorld(t, 0)
	admin := w.signedIn("admin")
	w.port.stopErr = ingest.ErrNoPlay
	gone := w.request(request{method: http.MethodPost, path: "/api/v1/activity/nope/stop", cookies: admin})
	w.port.stopErr = errors.New("jellyfin unreachable")
	failed := w.request(request{method: http.MethodPost, path: "/api/v1/activity/p-a/stop", cookies: admin})

	if gone.Code != http.StatusNotFound || failed.Code != http.StatusBadGateway || strings.Contains(failed.Body.String(), "jellyfin unreachable") {
		t.Errorf("gone %d, failed %d %s", gone.Code, failed.Code, failed.Body)
	}
}

func TestStop_NeedsAdminOrTheScope(t *testing.T) {
	w := newLiveWorld(t, 0)

	for who, want := range map[string]int{
		"viewer": http.StatusForbidden, "user": http.StatusForbidden, "anonymous": http.StatusUnauthorized,
		"token activity:read": http.StatusForbidden, "token sessions:control": http.StatusAccepted,
	} {
		if got := w.as(who, http.MethodPost, "/api/v1/activity/p-a/stop"); got.Code != want {
			t.Errorf("%s: %d, want %d", who, got.Code, want)
		}
	}
}

// ROADMAP M1.9 / ARCHITECTURE 3.4: the audit event names who and what.
func TestStop_AuditedWithActorAndTarget(t *testing.T) {
	w := newLiveWorld(t, 0)
	w.request(request{method: http.MethodPost, path: "/api/v1/activity/p-a/stop", cookies: w.signedIn("admin"), body: `{"message":"private words"}`})

	got := w.as("admin", http.MethodGet, "/api/v1/audit")

	log := decode[struct {
		Items []struct {
			Action, Target, Outcome string
			AccountID               int64
		}
	}](t, got.Body.String())
	var found bool
	for _, item := range log.Items {
		if item.Action == "play.stop_requested" {
			found = true
			if item.AccountID != w.ids["admin"] || item.Target != "play p-a" || item.Outcome != "success" {
				t.Errorf("%+v", item)
			}
		}
	}
	if !found || strings.Contains(got.Body.String(), "private words") {
		t.Errorf("found %v in %s", found, got.Body)
	}
}

type closed struct {
	Closed int `json:"closed"`
}

func TestCloseOpenPlays_ClosesAServersPlaysAsAdminAndIsAudited(t *testing.T) {
	w := newLiveWorld(t, 0)
	admin := w.signedIn("admin")

	got := w.request(request{method: http.MethodPost, path: "/api/v1/maintenance/close-open-plays", cookies: admin, body: `{"serverId":1}`})
	unheld := w.request(request{method: http.MethodPost, path: "/api/v1/maintenance/close-open-plays", cookies: admin, body: `{"serverId":2}`})
	missing := w.request(request{method: http.MethodPost, path: "/api/v1/maintenance/close-open-plays", cookies: admin, body: `{}`})

	if got.Code != http.StatusOK || decode[closed](t, got.Body.String()).Closed != 2 || unheld.Code != http.StatusConflict ||
		missing.Code != http.StatusBadRequest {
		t.Errorf("%d %s, unheld %d, missing %d", got.Code, got.Body, unheld.Code, missing.Code)
	}
	if audited := w.as("admin", http.MethodGet, "/api/v1/audit").Body.String(); !strings.Contains(audited, "play.open_closed") || !strings.Contains(audited, "server 1") {
		t.Errorf("not in the audit log: %s", audited)
	}
}

func TestCloseOpenPlays_AdminOnly(t *testing.T) {
	w := newLiveWorld(t, 0)

	for who, want := range map[string]int{"viewer": http.StatusForbidden, "user": http.StatusForbidden, "anonymous": http.StatusUnauthorized} {
		if got := w.as(who, http.MethodPost, "/api/v1/maintenance/close-open-plays"); got.Code != want {
			t.Errorf("%s: %d, want %d", who, got.Code, want)
		}
	}
	_ = authz.Admin
	_ = web.CSRFHeader
}

// Each answer of the two commands is what the document promises for it.
func TestOpenAPI_ActivityCommandsMatchTheDocument(t *testing.T) {
	doc := spec(t)
	w := newLiveWorld(t, 0)
	admin := w.signedIn("admin")
	post := func(path, body string) {
		t.Helper()
		got := w.request(request{method: http.MethodPost, path: path, body: body, cookies: admin})
		item := strings.NewReplacer("/p-a/", "/{id}/", "/nope/", "/{id}/").Replace(path)
		conforms(t, doc, http.MethodPost, item, got)
	}

	post("/api/v1/activity/p-a/stop", `{"message":"hi"}`)
	post("/api/v1/activity/p-a/stop", `{"message":"`+strings.Repeat("x", 501)+`"}`)
	w.port.stopErr = ingest.ErrNoPlay
	post("/api/v1/activity/nope/stop", "")
	w.port.stopErr = errors.New("down")
	post("/api/v1/activity/p-a/stop", "")
	post("/api/v1/maintenance/close-open-plays", `{"serverId":1}`)
	post("/api/v1/maintenance/close-open-plays", `{"serverId":2}`)
	post("/api/v1/maintenance/close-open-plays", `{}`)
}
