package auth_test

import (
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/auth"
)

func TestNormalizeUsername(t *testing.T) {
	for raw, want := range map[string]string{
		"owner": "owner", "  Owner ": "owner", "ＯＷＮＥＲ": "owner", "a.b_c-1": "a.b_c-1",
		"ab": "", strings.Repeat("a", 65): "", "has space": "", "o'brien": "", "": "", "оwner": "", // a Cyrillic о
	} {
		got, err := auth.NormalizeUsername(raw)

		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q = %q, %v; want %q", raw, got, err, want)
		}
	}
}

func TestRedirect_AbsoluteOrProtocolRelativeTargetRefused(t *testing.T) {
	for target, want := range map[string]string{
		"/history": "/history", "/history?user=2#top": "/history?user=2#top", "/": "/",
		"": "/", "history": "/", "https://evil.example/": "/", "//evil.example/": "/",
		`/\evil.example`: "/", `\\evil.example`: "/", "/a\\b": "/", "javascript:alert(1)": "/",
		"/\t/evil.example": "/", "/\n/evil.example": "/", "/%": "/",
	} {
		if got := auth.RedirectPath(target); got != want {
			t.Errorf("%q = %q, want %q", target, got, want)
		}
	}
}
