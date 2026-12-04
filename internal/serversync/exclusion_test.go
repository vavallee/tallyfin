package serversync_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
	"github.com/vavallee/tallyfin/internal/serversync"
	"github.com/vavallee/tallyfin/internal/testfake/fixture"
)

// recorded answers every call with one recorded document.
type recorded struct {
	serversync.Gateway
	body  []byte
	calls int
}

func (r *recorded) Do(_ context.Context, _ int64, req outbound.Request) (*outbound.Response, error) {
	r.calls++
	if r.body == nil {
		return nil, errors.New("unreachable")
	}
	return &outbound.Response{Status: 200}, req.Parse(r.body)
}

// collectionFolder is the id the recorded ancestors name as the library.
func collectionFolder(t *testing.T, body []byte) string {
	t.Helper()
	var above []struct {
		ID   string `json:"Id"`
		Type string
	}
	if err := json.Unmarshal(body, &above); err != nil {
		t.Fatal(err)
	}
	for _, one := range above {
		if one.Type == "CollectionFolder" {
			return one.ID
		}
	}
	return ""
}

// one server holds a library flagged as the test says.
type directory struct {
	serversync.Store
	excluded []string
	user     bool
}

func (d directory) UserExcluded(context.Context, int64, string) (bool, error) { return d.user, nil }
func (d directory) ExcludedLibraries(context.Context, int64) ([]string, error) {
	return d.excluded, nil
}

// fixed is a configured server, whatever its number.
type fixed struct{ serversync.Servers }

func (fixed) Get(context.Context, int64) (servers.Server, error) {
	return servers.Server{ID: 1, UpstreamID: 1}, nil
}

func TestExclusion_LibraryResolvedFromFixture(t *testing.T) {
	for _, version := range []string{"10.11.11", "12.0.0", "12.4.0"} {
		for file, inALibrary := range map[string]bool{
			"ancestors-of-movie": true, "ancestors-of-episode": true, "ancestors-of-audio": true,
			"ancestors-of-audiobook": true, "ancestors-of-an-extra": false, "ancestors-without-a-user": false,
		} {
			body, err := os.ReadFile(filepath.Join("..", "jellyfin", "testdata", "jellyfin", version, "v10", file+".200.json")) //nolint:gosec // G304: a fixture
			if err != nil {
				t.Fatal(err)
			}
			library := collectionFolder(t, body)
			if (library != "") != inALibrary {
				t.Fatalf("%s %s: library %q", version, file, library)
			}
			flagged := []string{library}
			if library == "" {
				flagged = []string{fixture.ID(10)}
			}
			service := serversync.New(directory{excluded: flagged}, fixed{}, &recorded{body: body}, nil)

			got, err := service.Excluded(t.Context(), 1, fixture.ID(1), fixture.ID(100))

			if err != nil || got != inALibrary {
				t.Errorf("%s %s: excluded %v %v, want %v", version, file, got, err, inALibrary)
			}
		}
	}
}

func TestExclusion_ExcludedUserNeedsNoCall(t *testing.T) {
	jellyfin := &recorded{}
	service := serversync.New(directory{user: true}, fixed{}, jellyfin, nil)

	got, err := service.Excluded(t.Context(), 1, fixture.ID(1), fixture.ID(100))

	if err != nil || !got || jellyfin.calls != 0 {
		t.Errorf("%v %v, %d calls", got, err, jellyfin.calls)
	}
}

func TestExclusion_NothingExcludedNeedsNoCall(t *testing.T) {
	jellyfin := &recorded{}
	service := serversync.New(directory{}, fixed{}, jellyfin, nil)

	got, err := service.Excluded(t.Context(), 1, fixture.ID(1), fixture.ID(100))

	if err != nil || got || jellyfin.calls != 0 {
		t.Errorf("%v %v, %d calls", got, err, jellyfin.calls)
	}
}

// Not knowing the library is not a no: the caller must not store the play.
func TestExclusion_UnknownLibraryIsAnError(t *testing.T) {
	service := serversync.New(directory{excluded: []string{fixture.ID(10)}}, fixed{}, &recorded{}, nil)

	if _, err := service.Excluded(t.Context(), 1, fixture.ID(1), fixture.ID(100)); err == nil {
		t.Error("no error")
	}
}

func TestExclusion_LibraryOfAnItemIsAskedOnce(t *testing.T) {
	jellyfin := &recorded{body: []byte(`[{"Id":"` + fixture.ID(10) + `","Type":"CollectionFolder"}]`)}
	service := serversync.New(directory{excluded: []string{fixture.ID(10)}}, fixed{}, jellyfin, nil)

	first, err1 := service.Excluded(t.Context(), 1, fixture.ID(1), fixture.ID(100))
	second, err2 := service.Excluded(t.Context(), 1, fixture.ID(2), fixture.ID(100))

	if !first || !second || err1 != nil || err2 != nil || jellyfin.calls != 1 {
		t.Errorf("%v %v %v %v, %d calls", first, second, err1, err2, jellyfin.calls)
	}
}

// The flags themselves, as the database holds them.
func TestExclusion_FlagsAreReadFromTheDatabase(t *testing.T) {
	w := newWorld(t)
	if err := w.run(""); err != nil {
		t.Fatal(err)
	}
	item := fixture.ID(100)
	w.fake.SetDocument("GET /Items/{id}/Ancestors", []byte(`[{"Id":"`+fixture.ID(10)+`","Type":"CollectionFolder"}]`))
	excluded := func(user string) bool {
		t.Helper()
		got, err := w.sync.Excluded(t.Context(), w.server, user, item)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if excluded(fixture.ID(1)) || excluded(fixture.ID(99)) || w.fake.Count("GET /Items/{id}/Ancestors") != 0 {
		t.Error("excluded without a flag")
	}
	for _, flag := range []string{"keep_history = false", "excluded = true"} {
		w.exec(`update jellyfin_user set ` + flag + ` where name = 'one'`)
		if !excluded(fixture.ID(1)) || excluded(fixture.ID(2)) {
			t.Errorf("user %s", flag)
		}
		w.exec(`update jellyfin_user set keep_history = true, excluded = false`)
		w.exec(`update library set ` + flag + ` where name = 'Films'`)
		if !excluded(fixture.ID(2)) {
			t.Errorf("library %s", flag)
		}
		w.exec(`update library set keep_history = true, excluded = false`)
	}
}
