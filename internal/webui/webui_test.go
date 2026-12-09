package webui_test

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vavallee/tallyfin/internal/webui"
)

const index = `<!doctype html><title>Tallyfin</title><script type="module" src="/assets/app-1a2b.js"></script>`

func built() fstest.MapFS {
	return fstest.MapFS{
		"index.html":         {Data: []byte(index)},
		"assets/app-1a2b.js": {Data: []byte("export {}")},
		"favicon.svg":        {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
		".gitkeep":           {},
	}
}

func get(h http.Handler, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), method, path, nil))
	return w
}

func TestHandler_ServesTheIndexForEveryPageOfTheApp(t *testing.T) {
	h := webui.Handler(built())

	for _, path := range []string{"/", "/activity", "/users/42", "/index.html"} {
		got := get(h, http.MethodGet, path)
		if got.Code != http.StatusOK || got.Body.String() != index || !strings.HasPrefix(got.Header().Get("Content-Type"), "text/html") ||
			got.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %v %q", path, got.Code, got.Header(), got.Body)
		}
	}
}

// A hashed file never changes; a name without a hash may.
func TestHandler_CachesHashedAssetsForGood(t *testing.T) {
	h := webui.Handler(built())

	asset, icon := get(h, http.MethodGet, "/assets/app-1a2b.js"), get(h, http.MethodGet, "/favicon.svg")

	if asset.Code != http.StatusOK || asset.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.Contains(asset.Header().Get("Content-Type"), "javascript") {
		t.Errorf("asset: %d %v", asset.Code, asset.Header())
	}
	if icon.Code != http.StatusOK || icon.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("icon: %d %v", icon.Code, icon.Header())
	}
}

func TestHandler_AMissingFileIsNotThePage(t *testing.T) {
	h := webui.Handler(built())

	for _, path := range []string{"/assets/gone.js", "/assets/", "/assets", "/robots.txt", "/.gitkeep", "/../webui.go", "/a/../../etc/passwd.txt"} {
		if got := get(h, http.MethodGet, path); got.Code != http.StatusNotFound {
			t.Errorf("%s: %d %q", path, got.Code, got.Body)
		}
	}
}

func TestHandler_SaysWhenTheAppWasNotBuilt(t *testing.T) {
	got := get(webui.Handler(fstest.MapFS{".gitkeep": {}}), http.MethodGet, "/")

	if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "not built") {
		t.Errorf("%d %q", got.Code, got.Body)
	}
}

// ROADMAP M1.11, C15: the Content-Security-Policy allows no inline script and
// no inline style, so the built page must have none. It runs against what is
// embedded; where the app has to have been built, TALLYFIN_REQUIRE_WEB is set.
func TestEmbed_ServesIndexWithCSPNonceFreeStyles(t *testing.T) {
	if _, err := fs.Stat(webui.Files(), "index.html"); err != nil {
		if os.Getenv("TALLYFIN_REQUIRE_WEB") != "" {
			t.Fatalf("the web app was not built into the binary: %v", err)
		}
		t.Skip("the web app was not built; run `make web-build`")
	}
	h := webui.Handler(webui.Files())

	page := get(h, http.MethodGet, "/").Body.String()

	for what, pattern := range map[string]string{
		"a style attribute": `(?i)<[^>]+\sstyle\s*=`, "a style element": `(?i)<style[\s>]`,
		"an inline script": `(?is)<script(?:\s[^>]*)?>\s*[^<\s]`, "an event handler": `(?i)<[^>]+\son[a-z]+\s*=`,
	} {
		if regexp.MustCompile(pattern).MatchString(page) {
			t.Errorf("the page has %s", what)
		}
	}
	assets := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(assets) == 0 {
		t.Error("the page names no file")
	}
	for _, asset := range assets {
		if got := get(h, http.MethodGet, asset[1]); got.Code != http.StatusOK || got.Body.Len() == 0 {
			t.Errorf("%s: %d", asset[1], got.Code)
		}
	}
}
