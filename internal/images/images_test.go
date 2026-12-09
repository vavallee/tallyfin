package images_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/images"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

const (
	png      = "\x89PNG\r\n\x1a\n0123456789"
	modified = "Fri, 01 May 2026 12:00:00 GMT"
)

// source answers as Jellyfin does: a body, or 304 to the date it gave.
type source struct {
	mu    sync.Mutex
	body  string
	err   error
	calls []string // "item kind tag width since"
}

func (s *source) Image(_ context.Context, _ int64, item, kind, tag string, width int, since string) (jellyfin.Image, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, strings.Join([]string{item, kind, tag, itoa(width), since}, "|"))
	if s.err != nil {
		return jellyfin.Image{}, s.err
	}
	if since == modified {
		return jellyfin.Image{NotModified: true}, nil
	}
	return jellyfin.Image{Body: []byte(s.body), ContentType: "image/png", LastModified: modified}, nil
}

func (s *source) set(body string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.body, s.err = body, err
}

func (s *source) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func itoa(n int) string { return strconv.Itoa(n) }

type rig struct {
	*images.Service
	source *source
	dir    string
	mu     sync.Mutex
	at     time.Time
}

func (r *rig) now() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.at
}

func (r *rig) pass(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at = r.at.Add(d)
}

func newRig(t *testing.T, tune func(*images.Config)) *rig {
	t.Helper()
	r := &rig{source: &source{body: png}, dir: filepath.Join(t.TempDir(), "images"), at: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}
	cfg := images.Config{Dir: r.dir, Source: r.source, Now: r.now}
	if tune != nil {
		tune(&cfg)
	}
	r.Service = images.New(cfg)
	return r
}

func (r *rig) get(t *testing.T, ref images.Ref) images.Picture {
	t.Helper()
	p, err := r.Get(t.Context(), ref)
	if err != nil {
		t.Fatalf("Get %+v: %v", ref, err)
	}
	return p
}

func (r *rig) files(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir(r.dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func ref(item string) images.Ref {
	return images.Ref{Server: 1, Item: item, Kind: "Primary", Tag: "t1", Width: 300}
}

func TestGet_FetchesOnceAndThenServesTheCache(t *testing.T) {
	r := newRig(t, nil)

	first, second := r.get(t, ref("a")), r.get(t, ref("a"))

	if r.source.count() != 1 || string(first.Body) != png || string(second.Body) != png || first.ContentType != "image/png" ||
		first.ETag == "" || first.ETag != second.ETag || r.files(t) != 1 {
		t.Errorf("%d calls, %+v", r.source.count(), second)
	}
}

func TestGet_EachRefIsItsOwnEntry(t *testing.T) {
	r := newRig(t, nil)
	base := ref("a")
	others := []images.Ref{base, base, base, base, base}
	others[1].Server, others[2].Kind, others[3].Tag, others[4].Width = 2, "Backdrop", "t2", 600

	for _, o := range others {
		r.get(t, o)
	}

	if r.source.count() != 5 || r.files(t) != 5 {
		t.Errorf("%d calls, %d files", r.source.count(), r.files(t))
	}
}

// ROADMAP M1.10, B46: a held picture is asked for again conditionally and kept.
func TestImages_ConditionalRequestReusesCache(t *testing.T) {
	for name, c := range map[string]struct {
		tag          string
		before, then time.Duration
	}{"tagged": {"t1", 23 * time.Hour, 2 * time.Hour}, "untagged": {"", 4 * time.Minute, 2 * time.Minute}} {
		r := newRig(t, nil)
		held := ref("a")
		held.Tag = c.tag
		r.get(t, held)
		r.pass(c.before)
		r.get(t, held)
		if r.source.count() != 1 {
			t.Errorf("%s: asked again while fresh", name)
		}
		r.pass(c.then)
		r.source.set("changed, but the server says it has not", nil)

		got := r.get(t, held)
		r.get(t, held) // fresh again

		if r.source.count() != 2 || !strings.HasSuffix(r.source.calls[1], "|"+modified) || string(got.Body) != png {
			t.Errorf("%s: %v, %q", name, r.source.calls, got.Body)
		}
	}
}

func TestGet_ServesWhatItHoldsWhenTheServerCannotBeAsked(t *testing.T) {
	r := newRig(t, nil)
	r.get(t, ref("a"))
	r.pass(48 * time.Hour)
	r.source.set("", images.ErrUnavailable)

	held := r.get(t, ref("a"))
	_, err := r.Get(t.Context(), ref("b"))

	if string(held.Body) != png || !errors.Is(err, images.ErrUnavailable) {
		t.Errorf("%q, %v", held.Body, err)
	}
}

func TestGet_APictureThatIsGoneIsDropped(t *testing.T) {
	r := newRig(t, nil)
	r.get(t, ref("a"))
	r.pass(48 * time.Hour)
	r.source.set("", images.ErrNotFound)

	_, err := r.Get(t.Context(), ref("a"))

	if !errors.Is(err, images.ErrNotFound) || r.files(t) != 0 {
		t.Errorf("%v, %d files", err, r.files(t))
	}
}

// What is served comes from Tallyfin's origin, so it must be a picture
// whatever the server claims.
func TestGet_RefusesWhatIsNotAPicture(t *testing.T) {
	for _, body := range []string{"<svg xmlns='http://www.w3.org/2000/svg'><script/></svg>", "<html><script>x</script>", "", "{}"} {
		r := newRig(t, nil)
		r.source.set(body, nil)

		_, err := r.Get(t.Context(), ref("a"))

		if !errors.Is(err, images.ErrNotImage) || r.files(t) != 0 {
			t.Errorf("%q: %v, %d files", body, err, r.files(t))
		}
	}
}

func TestGet_KeepsNothingWhenTheCacheIsOff(t *testing.T) {
	r := newRig(t, func(c *images.Config) { c.Enabled = func(context.Context) bool { return false } })

	r.get(t, ref("a"))
	got := r.get(t, ref("a"))

	if r.source.count() != 2 || r.files(t) != 0 || string(got.Body) != png {
		t.Errorf("%d calls, %d files", r.source.count(), r.files(t))
	}
}

func TestGet_ADamagedEntryIsFetchedAgain(t *testing.T) {
	r := newRig(t, nil)
	r.get(t, ref("a"))
	entries, err := os.ReadDir(r.dir)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, entries[0].Name()), []byte("rubbish"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := r.get(t, ref("a"))

	if string(got.Body) != png || r.source.count() != 2 {
		t.Errorf("%q after %d calls", got.Body, r.source.count())
	}
}

// The name of a file never comes from the caller's words.
func TestGet_NamesCannotLeaveTheDirectory(t *testing.T) {
	r := newRig(t, nil)

	r.get(t, images.Ref{Server: 1, Item: "../../escape", Kind: "../x", Tag: "/etc/passwd", Width: 300})

	if r.files(t) != 1 {
		t.Errorf("%d files", r.files(t))
	}
}

func TestPurge_RemovesWhatIsUnused(t *testing.T) {
	r := newRig(t, nil)
	r.get(t, ref("old"))
	r.get(t, ref("used"))
	r.pass(20 * 24 * time.Hour)
	r.get(t, ref("used"))
	r.pass(20 * 24 * time.Hour)

	n, err := r.Purge(t.Context())

	if err != nil || n != 1 || r.files(t) != 1 {
		t.Errorf("removed %d, %v, %d left", n, err, r.files(t))
	}
	calls := r.source.count()
	r.pass(time.Minute)
	r.source.set("", images.ErrUnavailable)
	r.get(t, ref("used")) // still held
	if _, err := r.Get(t.Context(), ref("old")); err == nil || r.source.count() <= calls {
		t.Errorf("the unused one was kept: %v", err)
	}
}

func TestPurge_TrimsToTheSizeLeastRecentlyUsedFirst(t *testing.T) {
	r := newRig(t, func(c *images.Config) { c.MaxSize = 500 })
	r.source.set(png+strings.Repeat("x", 100), nil)
	for _, item := range []string{"one", "two", "three"} {
		r.get(t, ref(item))
		r.pass(time.Hour)
	}
	r.get(t, ref("one"))

	n, err := r.Purge(t.Context())

	if err != nil || n != 1 || r.files(t) != 2 {
		t.Fatalf("removed %d, %v, %d left", n, err, r.files(t))
	}
	r.source.set("", images.ErrUnavailable)
	r.get(t, ref("one"))
	r.get(t, ref("three"))
}

func TestClear_RemovesEverything(t *testing.T) {
	r := newRig(t, nil)
	if n, err := r.Clear(t.Context()); n != 0 || err != nil {
		t.Errorf("an empty cache: %d %v", n, err)
	}
	r.get(t, ref("a"))
	r.get(t, ref("b"))

	n, err := r.Clear(t.Context())

	if n != 2 || err != nil || r.files(t) != 0 {
		t.Errorf("%d %v, %d left", n, err, r.files(t))
	}
}

func TestGet_NoRaceBetweenReadersAndClear(t *testing.T) {
	r := newRig(t, nil)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if p, err := r.Get(t.Context(), ref("a")); err != nil || string(p.Body) != png {
				t.Error(err, p.Body)
			}
		})
		wg.Go(func() { _, _ = r.Clear(t.Context()) })
	}
	wg.Wait()
}

// Widths are a short list, so a caller cannot fill the cache with one picture.
func TestWidth_IsOneOfAShortList(t *testing.T) {
	for requested, want := range map[int]int{0: 600, 1: 100, 100: 100, 101: 200, 299: 300, 600: 600, 700: 800, 1500: 1920, 5000: 1920} {
		if got := images.Width(requested); got != want {
			t.Errorf("Width(%d) = %d, want %d", requested, got, want)
		}
	}
}
