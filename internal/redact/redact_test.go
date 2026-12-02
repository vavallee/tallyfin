package redact_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/redact"
)

const canary = "c4n4ry-5ecret-value"

func assertRedacted(t *testing.T, input, got string) {
	t.Helper()
	if strings.Contains(got, canary) {
		t.Errorf("secret survived:\n in  %s\n out %s", input, got)
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Errorf("no redaction marker:\n in  %s\n out %s", input, got)
	}
}

func TestRedact_Patterns(t *testing.T) {
	var inputs []string
	for _, name := range redact.Names() {
		for _, written := range []string{name, strings.ToUpper(name)} {
			inputs = append(inputs,
				"https://host.invalid/p?"+written+"="+canary+"&x=1",
				written+": "+canary,
				fmt.Sprintf(`{%q: %q}`, written, canary),
			)
		}
	}
	inputs = append(inputs,
		`MediaBrowser Client="tallyfin", Token="`+canary+`"`,
		`Authorization: MediaBrowser Token="`+canary+`"`,
		`{"AccessToken":"`+canary+`","User":{"Name":"a"}}`,
		`{"password":"before\"`+canary+`"}`,
		`{"Set-Cookie":["a=1","b=`+canary+`"]}`,
		"map[X-Emby-Token:["+canary+"]]",
		"host=db password="+canary+" dbname=x",
		"postgres://tallyfin:"+canary+"@db:5432/tallyfin",
		"https://"+canary+"@host.invalid/feed",
		"https://discord.com/api/webhooks/123456/"+canary,
		"https://discordapp.com/api/v10/webhooks/123456/"+canary+"?wait=true",
		"https://hooks.slack.com/services/T000/B000/"+canary,
		"https://hooks.slack.com/triggers/T000/123/"+canary,
		"https://api.telegram.org/bot123456:"+canary+"/sendMessage",
		"https://api.telegram.org/bot123456%3A"+canary+"/sendMessage",
		"Bearer tfy_abc123_"+canary,
	)
	for _, input := range inputs {
		assertRedacted(t, input, redact.String(input))
	}
}

func TestRedact_NameListCoversTheKnownNames(t *testing.T) {
	names := strings.Join(redact.Names(), " ")
	for _, want := range []string{"api_key", "apikey", "token", "access_token", "accesstoken", "password", "pw", "secret", "authorization", "cookie", "x-emby-token"} {
		if !strings.Contains(" "+names+" ", " "+want+" ") {
			t.Errorf("name list lacks %s", want)
		}
	}
}

func TestRedact_KeepsTheRestOfTheMessage(t *testing.T) {
	for input, want := range map[string]string{
		"":                                       "",
		"invalid token":                          "invalid token",
		"tokenizer failed":                       "tokenizer failed",
		"passwordless=true":                      "passwordless=true",
		"session_id=abc pw_x=1":                  "session_id=abc pw_x=1",
		"GET /Sessions?api_key=a&fields=x: 401":  "GET /Sessions?api_key=[REDACTED]&fields=x: 401",
		"postgres://tallyfin:a@db:5432/tallyfin": "postgres://tallyfin:[REDACTED]@db:5432/tallyfin",
		"https://discord.com/api/webhooks/1/a: 404": "https://discord.com/api/webhooks/[REDACTED]: 404",
	} {
		if got := redact.String(input); got != want {
			t.Errorf("String(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestRedact_DropsOversizeInput(t *testing.T) {
	if got := redact.String(strings.Repeat("a", 1<<20+1)); got != "[REDACTED]" {
		t.Errorf("oversize input kept (%d bytes)", len(got))
	}
}

func TestRedact_URLError(t *testing.T) {
	original := &url.Error{Op: "Get", URL: "https://api.telegram.org/bot1:" + canary + "/x", Err: context.DeadlineExceeded}
	for _, input := range []error{original, fmt.Errorf("send: %w", original)} {
		got := redact.Error(input)

		assertRedacted(t, input.Error(), got.Error())
		if !errors.Is(got, context.DeadlineExceeded) {
			t.Error("the cause is no longer matched by errors.Is")
		}
	}

	var urlErr *url.Error
	if !errors.As(redact.Error(original), &urlErr) || strings.Contains(urlErr.URL, canary) {
		t.Errorf("the URL inside the returned *url.Error is not redacted: %v", urlErr)
	}
	var raw *url.Error
	if errors.As(redact.Error(fmt.Errorf("send: %w", original)), &raw) {
		t.Errorf("the unredacted *url.Error is reachable through a wrapper: %v", raw.URL)
	}
	if redact.Error(nil) != nil {
		t.Error("Error(nil) != nil")
	}
}

type payload struct {
	Server string
	APIKey string `json:"apiKey"`
	Nested map[string]any
}

func TestRedact_LogFields(t *testing.T) {
	var out bytes.Buffer
	log := redact.NewLogger(&out, slog.LevelDebug)

	log.Info("request ?api_key="+canary,
		"token", canary,
		"keyring", canary,
		"database_url", canary,
		"url", "https://host.invalid/?token="+canary,
		"error", errors.New("password="+canary),
		"header", http.Header{"Authorization": {"Bearer " + canary}, "Set-Cookie": {"a=1", canary}},
		"struct", payload{Server: "s", APIKey: canary, Nested: map[string]any{"list": []any{"secret=" + canary}}},
		"bytes", []byte("token="+canary),
		slog.Group("g", "password", canary),
	)
	log.With("secret", canary).WithGroup("w").Info("again", "client_secret", canary)

	assertRedacted(t, "logger", out.String())
}

func TestRedact_LogKeepsHarmlessFields(t *testing.T) {
	var out bytes.Buffer
	log := redact.NewLogger(&out, slog.LevelInfo)

	log.Info("ok", "session_id", "abc", "token_id", "t1", "count", 7, "struct", payload{Server: "s1"})
	log.Debug("hidden")

	var line map[string]any
	if err := json.NewDecoder(&out).Decode(&line); err != nil {
		t.Fatal(err)
	}
	if line["session_id"] != "abc" || line["token_id"] != "t1" || line["count"] != float64(7) {
		t.Errorf("harmless fields changed: %v", line)
	}
	if s, ok := line["struct"].(map[string]any); !ok || s["Server"] != "s1" {
		t.Errorf("struct field = %v", line["struct"])
	}
	if _, err := out.ReadByte(); !errors.Is(err, io.EOF) {
		t.Error("a debug line was written at info level")
	}
}

// Shapes that a first version of the rules let through.
func TestRedact_HarderShapes(t *testing.T) {
	for _, input := range []string{
		// A name with a prefix.
		"smtp_password=" + canary,
		"jellyfin_api_key: " + canary,
		`{"CurrentPassword":"` + canary + `"}`,
		"NewPw=" + canary,
		// Punctuation at the start of a value.
		"password=[" + canary,
		"https://host.invalid/?token=]" + canary,
		// A quoted connection-string value.
		"host=db password='a " + canary + "' dbname=x",
		// JSON quoted inside another string.
		`upstream said "{\"AccessToken\":\"` + canary + `\"}"`,
	} {
		assertRedacted(t, input, redact.String(input))
	}
}

func TestRedact_LogGroupNamedLikeASecret(t *testing.T) {
	var out bytes.Buffer
	log := redact.NewLogger(&out, slog.LevelInfo)

	log.Info("a", slog.Group("token", "value", canary))
	log.WithGroup("credential").Info("b", "value", canary)

	assertRedacted(t, "grouped fields", out.String())
}
