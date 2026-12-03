package redact_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/redact"
)

func logUsers(options ...redact.Option) string {
	var out strings.Builder
	log := redact.NewLogger(&out, slog.LevelInfo, options...)
	log.Info("signed in", "username", "alice-a", "user_name", "alice-b", "user", "alice-c",
		"UserName", "alice-d", "item", map[string]any{"userName": "alice-e", "title": "kept"})
	log.With("jellyfin_username", "alice-f").WithGroup("user").Info("seen", "name", "alice-g", "user_id", 42)
	return out.String()
}

func TestLog_UsernameMaskedWhenSwitchOn(t *testing.T) {
	got := logUsers(redact.MaskUsernames())

	if strings.Contains(got, "alice") || !strings.Contains(got, "kept") || !strings.Contains(got, `"user_id":42`) {
		t.Errorf("log:\n%s", got)
	}
}

func TestLog_UsernameKeptWhenSwitchOff(t *testing.T) {
	got := logUsers()

	for _, name := range []string{"alice-a", "alice-b", "alice-c", "alice-d", "alice-e", "alice-f", "alice-g"} {
		if !strings.Contains(got, name) {
			t.Errorf("%s is missing:\n%s", name, got)
		}
	}
}
