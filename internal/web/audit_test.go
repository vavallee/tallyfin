package web_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/web"
)

const auditPath = "/api/v1/audit"

type auditRow struct {
	AccountID  int64  `json:"accountId"`
	TokenID    int64  `json:"tokenId"`
	AuthMethod string `json:"authMethod"`
	Address    string `json:"address"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	Outcome    string `json:"outcome"`
	RequestID  string `json:"requestId"`
	OccurredAt string `json:"occurredAt"`
}

type auditPage struct {
	Items      []auditRow `json:"items"`
	NextCursor string     `json:"nextCursor"`
}

func (w *world) auditPage(query string) (auditPage, string) {
	w.t.Helper()
	got := w.request(request{path: auditPath + query, cookies: w.signedIn("viewer")})
	var page auditPage
	if err := json.Unmarshal(got.Body.Bytes(), &page); err != nil || got.Code != http.StatusOK {
		w.t.Fatalf("audit = %d %s", got.Code, got.Body)
	}
	return page, got.Body.String()
}

func TestAudit_EveryMutatingRouteDeclaresAnEvent(t *testing.T) {
	for _, route := range web.Routes(deps()) {
		if route.Method != http.MethodGet && route.Method != http.MethodHead && route.Audit == "" {
			t.Errorf("%s %s declares no audit action", route.Method, route.Path)
		}
	}
}

func TestAudit_AccountLifeIsRecorded(t *testing.T) {
	w := newWorld(t, deps())
	owner, viewer := w.ids["admin"], w.ids["viewer"]
	w.signInFrom("192.0.2.1:1", "owner", "typed-by-mistake")
	w.signInFrom("192.0.2.2:1", "nobody", "not the password")
	signed := w.signIn("owner", password)
	cookies := signed.Result().Cookies()
	created := w.createToken(cookies, `{"name":"a","scopes":["stats:read"]}`)
	id := tokenID(t, created)
	w.request(request{method: http.MethodDelete, path: tokensPath + "/" + id, cookies: cookies})
	w.request(request{method: http.MethodDelete, path: tokensPath + "/999999", cookies: cookies})
	changed := w.changePassword(cookies, password, "a whole new password")
	w.request(request{method: http.MethodPost, path: signOutPath, cookies: changed.Result().Cookies()})

	page, raw := w.auditPage("")

	slices.Reverse(page.Items)
	var got []string
	for _, e := range page.Items {
		got = append(got, strings.Join([]string{
			e.Action, e.Outcome, strconv.FormatInt(e.AccountID, 10), e.AuthMethod, e.Target,
		}, "|"))
		if e.RequestID == "" || e.Address == "" || e.OccurredAt == "" {
			t.Errorf("incomplete: %+v", e)
		}
	}
	o := strconv.FormatInt(owner, 10)
	want := []string{
		"auth.sign_in|failure|" + o + "|password|",
		"auth.sign_in|failure|0|password|",
		"auth.sign_in|success|" + o + "|password|",
		"token.created|success|" + o + "|session|token " + id,
		"token.revoked|success|" + o + "|session|token " + id,
		"token.revoked|failure|" + o + "|session|token 999999",
		"auth.password_changed|success|" + o + "|session|account " + o,
		"auth.sign_out|success|" + o + "|session|",
	}
	if !slices.Equal(got, want) || viewer == 0 {
		t.Errorf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	secret := decodeToken(t, created).Token
	for _, typed := range []string{password, "typed-by-mistake", "nobody", "a whole new password", secret, cookies[0].Value} {
		if strings.Contains(raw, typed) {
			t.Errorf("%q is in the audit log", typed)
		}
	}
}

func TestAudit_SetupIsRecorded(t *testing.T) {
	w := emptyWorld(t, deps())
	token, err := w.deps.Auth.NewSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	setup := func(with string) {
		w.request(request{method: http.MethodPost, path: "/api/v1/setup",
			body: body(map[string]string{"setupToken": with, "username": "owner", "password": password})})
	}

	setup("guess")
	setup(token)

	events, err := w.deps.Audit.List(t.Context(), 0, 10)
	if err != nil || len(events) != 2 || events[1].Outcome != "failure" || events[1].AccountID != 0 ||
		events[0].Outcome != "success" || events[0].AccountID == 0 || events[0].Method != "setup" ||
		events[0].Action != "setup.owner_created" {
		t.Errorf("events = %+v, %v", events, err)
	}
}

func TestAudit_ListIsPaged(t *testing.T) {
	w := newWorld(t, deps())
	for range 5 {
		w.signIn("nobody", "not the password")
	}

	first, _ := w.auditPage("?limit=2")
	second, _ := w.auditPage("?limit=2&cursor=" + first.NextCursor)
	third, _ := w.auditPage("?limit=2&cursor=" + second.NextCursor)

	if len(first.Items) != 2 || len(second.Items) != 2 || len(third.Items) != 1 || third.NextCursor != "" ||
		first.Items[1].RequestID == second.Items[0].RequestID {
		t.Errorf("pages %d, %d, %d (next %q)", len(first.Items), len(second.Items), len(third.Items), third.NextCursor)
	}
	for _, query := range []string{"?limit=0", "?limit=201", "?limit=x", "?cursor=nonsense"} {
		got := w.request(request{path: auditPath + query, cookies: w.signedIn("admin")})
		expect(t, query, got, http.StatusBadRequest, "")
	}
}

func TestAudit_ListIsForAdminsViewersAndTheScope(t *testing.T) {
	w := newWorld(t, deps())

	for who, want := range map[string]int{
		"anonymous": 401, "user": 403, "viewer": 200, "admin": 200,
		"token audit:read": 200, "token " + string(authz.Scopes()[0]): 403,
	} {
		if got := w.as(who, http.MethodGet, auditPath); got.Code != want {
			t.Errorf("%s = %d, want %d", who, got.Code, want)
		}
	}
}
