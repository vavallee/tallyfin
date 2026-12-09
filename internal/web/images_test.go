package web_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/vavallee/tallyfin/internal/images"
)

const (
	itemA   = "0123456789abcdef0123456789abcdef"
	itemB   = "abcdef01-2345-6789-abcd-ef0123456789"
	picture = "\x89PNG\r\n\x1a\nbytes"
)

type pictures struct {
	mu      sync.Mutex
	asked   []images.Ref
	err     error
	cleared int
}

func (p *pictures) Get(_ context.Context, ref images.Ref) (images.Picture, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, ref)
	if p.err != nil {
		return images.Picture{}, p.err
	}
	return images.Picture{ContentType: "image/png", ETag: `"abc"`, Body: []byte(picture)}, nil
}

func (p *pictures) Clear(context.Context) (int, error) {
	p.cleared++
	return 3, nil
}

type imageWorld struct {
	*world
	pictures *pictures
	links    *linked
}

func newImageWorld(t *testing.T) *imageWorld {
	t.Helper()
	l := &imageWorld{pictures: &pictures{}, links: &linked{by: map[int64]map[int64]map[string]bool{}, played: map[string]bool{}}}
	d := deps()
	d.Images, d.Links = l.pictures, l.links
	l.world = newWorld(t, d)
	return l
}

func imagePath(item, kind string) string { return "/api/v1/images/1/" + item + "/" + kind }

func TestImages_ServesThePictureWithItsValidator(t *testing.T) {
	w := newImageWorld(t)

	got := w.as("viewer", http.MethodGet, imagePath(itemA, "Primary")+"?tag=ab12&maxWidth=250")

	if got.Code != http.StatusOK || got.Body.String() != picture || got.Header().Get("Content-Type") != "image/png" ||
		got.Header().Get("ETag") != `"abc"` || got.Header().Get("Cache-Control") != "private, max-age=86400" ||
		got.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("%d %v", got.Code, got.Header())
	}
	want := images.Ref{Server: 1, Item: itemA, Kind: "Primary", Tag: "ab12", Width: images.Width(250)}
	if len(w.pictures.asked) != 1 || w.pictures.asked[0] != want {
		t.Errorf("%+v", w.pictures.asked)
	}
	untagged := w.as("viewer", http.MethodGet, imagePath(itemB, "Backdrop"))
	if untagged.Code != http.StatusOK || untagged.Header().Get("Cache-Control") != "private, max-age=300" ||
		w.pictures.asked[1].Width != images.Width(0) {
		t.Errorf("%d %v %+v", untagged.Code, untagged.Header(), w.pictures.asked)
	}
}

func TestImages_ABrowserThatHoldsItIsToldSo(t *testing.T) {
	w := newImageWorld(t)

	for _, held := range []string{`"abc"`, `W/"abc"`, `"zzz", "abc"`, `*`} {
		got := w.request(request{path: imagePath(itemA, "Primary"), cookies: w.signedIn("admin"), header: map[string]string{"If-None-Match": held}})
		if got.Code != http.StatusNotModified || got.Body.Len() != 0 || got.Header().Get("ETag") != `"abc"` {
			t.Errorf("%s: %d %q", held, got.Code, got.Body)
		}
	}
}

// ROADMAP M1.10, C4: no URL, and nothing but ids and known types.
func TestImages_RejectsAnythingButIDsAndKnownTypes(t *testing.T) {
	w := newImageWorld(t)
	admin := w.signedIn("admin")

	for _, path := range []string{
		"/api/v1/images/0/" + itemA + "/Primary", "/api/v1/images/x/" + itemA + "/Primary",
		imagePath("abc", "Primary"), imagePath("..%2F..%2FUsers", "Primary"), imagePath(itemA+"0", "Primary"),
		imagePath(itemA, "primary"), imagePath(itemA, "Chapter"), imagePath(itemA, "..%2F..%2FSystem"),
		imagePath(itemA, "Primary") + "?url=http://169.254.169.254/", imagePath(itemA, "Primary") + "?tag=a%2F..",
		imagePath(itemA, "Primary") + "?tag=" + strings.Repeat("a", 65), imagePath(itemA, "Primary") + "?maxWidth=0",
		imagePath(itemA, "Primary") + "?maxWidth=-1", imagePath(itemA, "Primary") + "?maxWidth=abc",
		imagePath(itemA, "Primary") + "?tag=a&tag=b",
	} {
		got := w.request(request{path: path, cookies: admin})
		if got.Code != http.StatusBadRequest && got.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", path, got.Code, got.Body)
		}
	}
	if len(w.pictures.asked) != 0 {
		t.Errorf("asked for %+v", w.pictures.asked)
	}
}

// ROADMAP M1.10: the data scope; a user sees the art of what they played.
func TestImages_UserCannotFetchItemOutsideScope(t *testing.T) {
	w := newImageWorld(t)
	w.links.allow(w.ids["user"], 1, itemA)

	own := w.as("user", http.MethodGet, imagePath(itemA, "Primary"))
	other := w.as("user", http.MethodGet, imagePath(itemB, "Primary"))
	elsewhere := w.as("user", http.MethodGet, "/api/v1/images/2/"+itemA+"/Primary")

	if own.Code != http.StatusOK || other.Code != http.StatusNotFound || elsewhere.Code != http.StatusNotFound ||
		strings.Contains(other.Body.String(), "PNG") || len(w.pictures.asked) != 1 {
		t.Errorf("own %d, other %d, elsewhere %d, asked %+v", own.Code, other.Code, elsewhere.Code, w.pictures.asked)
	}
}

func TestImages_Access(t *testing.T) {
	w := newImageWorld(t)

	for who, want := range map[string]int{
		"anonymous": http.StatusUnauthorized, "admin": http.StatusOK, "viewer": http.StatusOK,
		"token catalogue:read": http.StatusOK, "token history:read": http.StatusForbidden,
	} {
		if got := w.as(who, http.MethodGet, imagePath(itemA, "Primary")); got.Code != want {
			t.Errorf("%s: %d, want %d", who, got.Code, want)
		}
	}
}

func TestImages_AnswersWhatWentWrong(t *testing.T) {
	w := newImageWorld(t)

	for err, want := range map[error]int{
		images.ErrNotFound: http.StatusNotFound, images.ErrUnavailable: http.StatusBadGateway, images.ErrNotImage: http.StatusBadGateway,
	} {
		w.pictures.err = err
		got := w.as("admin", http.MethodGet, imagePath(itemA, "Primary"))
		conforms(t, spec(t), http.MethodGet, "/api/v1/images/{server}/{item}/{type}", got)
		if got.Code != want {
			t.Errorf("%v: %d, want %d", err, got.Code, want)
		}
	}
}

func TestClearCache_AdminOnlyImagesOnlyAndAudited(t *testing.T) {
	w := newImageWorld(t)
	admin := w.signedIn("admin")
	clearing := func(query string) request {
		return request{method: http.MethodPost, path: "/api/v1/maintenance/clear-cache" + query, cookies: admin}
	}

	got := w.request(clearing("?kind=images"))
	other := w.request(clearing("?kind=exports"))
	none := w.request(clearing(""))

	conforms(t, spec(t), http.MethodPost, "/api/v1/maintenance/clear-cache", got)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"removed":3`) || other.Code != http.StatusBadRequest ||
		none.Code != http.StatusBadRequest || w.pictures.cleared != 1 {
		t.Errorf("%d %s, other %d, none %d, cleared %d", got.Code, got.Body, other.Code, none.Code, w.pictures.cleared)
	}
	if viewer := w.as("viewer", http.MethodPost, "/api/v1/maintenance/clear-cache?kind=images"); viewer.Code != http.StatusForbidden {
		t.Errorf("viewer: %d", viewer.Code)
	}
	if log := w.as("admin", http.MethodGet, "/api/v1/audit").Body.String(); !strings.Contains(log, "cache.cleared") {
		t.Errorf("not audited: %s", log)
	}
}
