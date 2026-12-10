package web_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/web"
)

// spec is the document as the server serves it.
func spec(t *testing.T) *openapi3.T {
	t.Helper()
	_, call := serveAs(t, deps())
	w := call("admin", http.MethodGet, "/api/v1/openapi.json")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("openapi.json = %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	loader := openapi3.NewLoader() // external references stay refused
	doc, err := loader.LoadFromData(w.Body.Bytes())
	if err != nil {
		t.Fatalf("load the document: %v", err)
	}
	return doc
}

// operations is the document's "METHOD path" set.
func operations(doc *openapi3.T) map[string]*openapi3.Operation {
	found := map[string]*openapi3.Operation{}
	for path, item := range doc.Paths.Map() {
		for method, operation := range item.Operations() {
			found[method+" "+path] = operation
		}
	}
	return found
}

func TestOpenAPI_DocumentIsValid(t *testing.T) {
	doc := spec(t)

	if err := doc.Validate(t.Context()); err != nil {
		t.Errorf("not a valid document: %v", err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.1") {
		t.Errorf("openapi = %q", doc.OpenAPI)
	}
}

// describes checks one operation states the route's rule.
func describes(t *testing.T, key string, route inbound.Route, operation *openapi3.Operation) {
	t.Helper()
	if authz.Public(route.Method, route.Path) {
		if operation.Security == nil || len(*operation.Security) != 0 || operation.Extensions["x-roles"] != nil {
			t.Errorf("%s is public: want security [] and no x-roles", key)
		}
		return
	}
	var roles []string
	listed, _ := operation.Extensions["x-roles"].([]any)
	for _, role := range listed {
		name, _ := role.(string)
		roles = append(roles, name)
	}
	want := []string{"admin"}
	for _, role := range route.Roles {
		want = append(want, string(role))
	}
	sort.Strings(roles)
	sort.Strings(want)
	scope, _ := operation.Extensions["x-token-scope"].(string)
	if !slices.Equal(roles, want) || scope != string(route.Scope) {
		t.Errorf("%s: x-roles %v x-token-scope %q, want %v %q", key, roles, scope, want, route.Scope)
	}
	describesSecurity(t, key, route, operation)
	for _, status := range []string{"401", "403"} {
		if operation.Responses.Value(status) == nil {
			t.Errorf("%s does not describe %s", key, status)
		}
	}
}

func TestOpenAPI_MatchesRouteTableBothWays(t *testing.T) {
	doc := spec(t)
	documented := operations(doc)

	for _, route := range web.Routes(deps()) {
		key := route.Method + " " + route.Path
		operation, ok := documented[key]
		if !ok {
			t.Errorf("%s is not in the document", key)
			continue
		}
		describes(t, key, route, operation)
		delete(documented, key)
	}

	for key := range documented {
		t.Errorf("%s is documented and not routed", key)
	}
	if len(doc.Security) == 0 {
		t.Error("the document has no global security requirement")
	}
}

// describesSecurity: a route no token may call offers the session cookie only.
func describesSecurity(t *testing.T, key string, route inbound.Route, operation *openapi3.Operation) {
	t.Helper()
	sessionOnly := operation.Security != nil && len(*operation.Security) == 1 && (*operation.Security)[0]["sessionCookie"] != nil
	switch {
	case route.Scope == "" && !sessionOnly:
		t.Errorf("%s takes no token: want security sessionCookie only", key)
	case route.Scope != "" && operation.Security != nil:
		t.Errorf("%s: want the global security", key)
	}
}

// conforms checks a response against what the document promises for it.
func conforms(t *testing.T, doc *openapi3.T, method, path string, w *httptest.ResponseRecorder) {
	t.Helper()
	item := doc.Paths.Value(path)
	if item == nil || item.GetOperation(method) == nil {
		t.Errorf("%s %s is not in the document", method, path)
		return
	}
	operation := item.GetOperation(method)
	if operation.Responses.Status(w.Code) == nil {
		t.Errorf("%s %s answered an undocumented %d", method, path, w.Code)
		return
	}
	err := openapi3filter.ValidateResponse(t.Context(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request: httptest.NewRequestWithContext(t.Context(), method, path, nil),
			Route:   &routers.Route{Spec: doc, Path: path, PathItem: item, Method: method, Operation: operation},
		},
		Status: w.Code, Header: w.Header(), Body: io.NopCloser(bytes.NewReader(w.Body.Bytes())),
		Options: &openapi3filter.Options{IncludeResponseStatus: true},
	})
	if err != nil {
		t.Errorf("%s %s %d does not match the document: %v\n%s", method, path, w.Code, err, w.Body)
	}
}

// Every GET operation is called, so a new one cannot go unchecked.
func TestOpenAPI_ResponsesMatchTheDocument(t *testing.T) {
	doc := spec(t)
	_, call := serveAs(t, deps())

	for key := range operations(doc) {
		method, path, _ := strings.Cut(key, " ")
		if method != http.MethodGet {
			if !probed[key] {
				t.Errorf("%s has no probe", key)
			}
			continue
		}
		conforms(t, doc, method, path, call("admin", method, path))
		if !authz.Public(method, path) {
			conforms(t, doc, method, path, call("anonymous", method, path))
			conforms(t, doc, method, path, call("token history:read", method, path))
		}
	}
}

const logPath = "/api/v1/system/log"

// probed are the other operations, each called by the test below.
var probed = map[string]bool{
	"POST /api/v1/setup": true, "POST /api/v1/auth/sign-in": true,
	"POST /api/v1/auth/sign-out": true, "POST /api/v1/auth/password": true,
	"POST /api/v1/tokens": true, "DELETE /api/v1/tokens/{id}": true,
	"PUT /api/v1/system/log": true, "PATCH /api/v1/settings": true,
	"POST /api/v1/servers": true, "PATCH /api/v1/servers/{id}": true,
	"DELETE /api/v1/servers/{id}": true, "POST /api/v1/servers/{id}/test": true,
	"POST /api/v1/servers/{id}/sync": true,
	// In activity_test.go, which has an activity port to ask.
	"POST /api/v1/activity/{id}/stop": true, "POST /api/v1/maintenance/close-open-plays": true,
	// In images_test.go.
	"POST /api/v1/maintenance/clear-cache": true,
	// In servers_test.go.
	"POST /api/v1/libraries/{id}/resync": true,
	"POST /api/v1/maintenance/regroup":   true,
	// In plays_test.go.
	"DELETE /api/v1/plays": true,
}

func TestOpenAPI_ResponsesToChangesMatchTheDocument(t *testing.T) {
	doc := spec(t)
	w := emptyWorld(t, deps())
	token, err := w.deps.Auth.NewSetupToken(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		got := w.request(request{method: http.MethodPost, path: path, body: body, cookies: cookies})
		conforms(t, doc, http.MethodPost, path, got)
		return got
	}

	post(setupPath, setupBody("guess", "owner", password), nil)
	post(setupPath, setupBody(token, "a b", password), nil)
	post(setupPath, setupBody(token, "owner", password), nil)
	post(setupPath, setupBody(token, "owner", password), nil)
	post("/api/v1/auth/sign-in", credentials("owner", "not the password"), nil)
	post("/api/v1/auth/sign-in", "{", nil)
	cookies := post("/api/v1/auth/sign-in", credentials("owner", password), nil).Result().Cookies()
	create := `{"name":"n","scopes":["stats:read"]}`
	created := post(tokensPath, create, cookies)
	post(tokensPath, create, cookies)
	post(tokensPath, `{"name":"","scopes":[]}`, cookies)
	post(tokensPath, create, nil)
	conforms(t, doc, http.MethodGet, tokensPath, w.request(request{path: tokensPath, cookies: cookies}))
	for _, id := range []string{tokenID(t, created), "999999", "x"} {
		conforms(t, doc, http.MethodDelete, tokensPath+"/{id}",
			w.request(request{method: http.MethodDelete, path: tokensPath + "/" + id, cookies: cookies}))
	}

	for _, change := range []string{`{"level":"warn"}`, `{"level":"loud"}`} {
		conforms(t, doc, http.MethodPut, logPath,
			w.request(request{method: http.MethodPut, path: logPath, body: change, cookies: cookies}))
	}

	for _, change := range []string{`{"test.flag":true,"test.password":"p"}`, `{"nope":1}`, `[]`} {
		conforms(t, doc, http.MethodPatch, settingsPath,
			w.request(request{method: http.MethodPatch, path: settingsPath, body: change, cookies: cookies}))
	}
	conforms(t, doc, http.MethodGet, settingsPath, w.request(request{path: settingsPath, cookies: cookies}))

	post(passwordPath, body(map[string]string{"currentPassword": "x", "newPassword": "y"}), cookies)
	post(passwordPath, body(map[string]string{"currentPassword": password, "newPassword": "short"}), cookies)
	fresh := post(passwordPath, body(map[string]string{"currentPassword": password, "newPassword": "a whole new password"}), cookies)
	post(signOutPath, "", nil)
	post(signOutPath, "", fresh.Result().Cookies())
}
