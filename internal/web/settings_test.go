package web_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/redact"
	"github.com/vavallee/tallyfin/internal/settings"
)

const settingsPath = "/api/v1/settings"

// testDefinitions are one setting of each kind, besides those of the build.
func testDefinitions() []settings.Definition {
	return append(settings.Definitions(),
		settings.Definition{Key: "test.flag", Kind: settings.Bool, Default: false},
		settings.Definition{Key: "test.count", Kind: settings.Int, Default: int64(2), Check: func(v any) error {
			if v.(int64) < 1 {
				return errors.New("at least 1")
			}
			return nil
		}},
		settings.Definition{Key: "test.password", Kind: settings.Secret},
	)
}

func patchSettings(w *world, changes string) (int, string) {
	got := w.request(request{method: http.MethodPatch, path: settingsPath, body: changes, cookies: w.signedIn("admin")})
	return got.Code, got.Body.String()
}

func TestSettings_ReadAndChange(t *testing.T) {
	w := newWorld(t, deps())

	code, body := patchSettings(w, `{"test.flag":true}`)
	got := w.as("viewer", http.MethodGet, settingsPath)

	if code != http.StatusOK || !strings.Contains(body, `{"key":"test.flag","type":"bool","value":true}`) {
		t.Errorf("patch %d %s", code, body)
	}
	expect(t, "get", got, http.StatusOK, `{"key":"test.count","type":"int","value":2}`)
	expect(t, "get", got, http.StatusOK, `{"key":"test.password","type":"secret","configured":false}`)
}

func TestSettings_UnknownKeyRefused(t *testing.T) {
	w := newWorld(t, deps())

	code, body := patchSettings(w, `{"nope":1,"test.count":0}`)

	if code != http.StatusBadRequest || !strings.Contains(body, `"field":"nope"`) || !strings.Contains(body, `"field":"test.count"`) {
		t.Errorf("%d %s", code, body)
	}
}

// Every secret setting there is: none is ever returned, in the answer to the
// change that sets it, in a later read, in the log or in the audit log.
func TestSettings_SecretNeverReturned_ConfiguredFlagOnly(t *testing.T) {
	out := &strings.Builder{}
	d := deps()
	d.Logger = redact.NewLogger(out, nil)
	w := newWorld(t, d)
	checked := 0
	for _, definition := range testDefinitions() {
		if definition.Kind != settings.Secret {
			continue
		}
		checked++
		canary := "canary-value-of-" + strings.ReplaceAll(definition.Key, ".", "-")
		change, err := json.Marshal(map[string]string{definition.Key: canary})
		if err != nil {
			t.Fatal(err)
		}

		_, set := patchSettings(w, string(change))
		read := w.as("admin", http.MethodGet, settingsPath).Body.String()
		trail := w.as("admin", http.MethodGet, "/api/v1/audit").Body.String()

		want := `{"key":"` + definition.Key + `","type":"secret","configured":true}`
		if !strings.Contains(set, want) || !strings.Contains(read, want) || !strings.Contains(trail, definition.Key) {
			t.Errorf("%s: %s\n%s\n%s", definition.Key, set, read, trail)
		}
		if strings.Contains(set+read+trail+out.String(), canary) {
			t.Errorf("%s was returned or logged", definition.Key)
		}
	}
	if checked == 0 {
		t.Fatal("no secret setting to check")
	}
}

func TestSettings_ChangeIsAuditedByKeyNameOnly(t *testing.T) {
	w := newWorld(t, deps())

	patchSettings(w, `{"test.flag":true,"test.count":7}`)
	trail := w.as("admin", http.MethodGet, "/api/v1/audit")

	expect(t, "audit", trail, http.StatusOK, `"action":"settings.changed","target":"test.count, test.flag"`)
}

func TestSettings_ViewerAndReadTokenCannotChange(t *testing.T) {
	w := newWorld(t, deps())

	viewer := w.request(request{method: http.MethodPatch, path: settingsPath, body: `{}`, cookies: w.signedIn("viewer")})
	read, _ := w.mint(w.ids["admin"], "reader", "settings:read")
	token := w.request(request{method: http.MethodPatch, path: settingsPath, body: `{}`, header: bearer(read)})

	if viewer.Code != http.StatusForbidden || token.Code != http.StatusForbidden {
		t.Errorf("viewer %d, token %d", viewer.Code, token.Code)
	}
}
