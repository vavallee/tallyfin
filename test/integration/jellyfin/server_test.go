//go:build integration

package jellyfinit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
)

// server is the disposable Jellyfin under test, as its administrator and its
// users see it. Tallyfin's own view of it is in client_test.go.
type server struct {
	base   string
	http   *outbound.Client
	admin  string // Authorization of the administrator
	apiKey string // the key Tallyfin uses
	// version is the server's, which decides what the tests expect of it.
	version jellyfin.Version
}

const (
	password = "synthetic-pass-1" // gitleaks:allow (the disposable server's users)
	appName  = "tallyfin"
)

var users = []string{"alice", "bob", "carol"} // alice administers

func authorization(client, device, token string) string {
	header := fmt.Sprintf(`MediaBrowser Client=%q, Device=%q, DeviceId=%q, Version="1.0.0"`,
		client, "synthetic device", device)
	if token != "" {
		header += fmt.Sprintf(`, Token=%q`, token)
	}
	return header
}

// send makes one request. in, when not nil, is sent as JSON.
func (s *server) send(ctx context.Context, method, path, auth string, in any) (*outbound.Response, error) {
	var body io.Reader
	if in != nil {
		encoded, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", auth)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return s.http.Do(req)
}

// call is send that expects success and reads the answer into out.
func (s *server) call(ctx context.Context, method, path, auth string, in, out any) error {
	resp, err := s.send(ctx, method, path, auth, in)
	if err != nil {
		return err
	}
	if resp.Status < 200 || resp.Status > 299 {
		return fmt.Errorf("%s %s: status %d: %.200s", method, path, resp.Status, resp.Body)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(resp.Body, out)
}

// poll retries until done or ctx ends.
func poll(ctx context.Context, what string, done func() (bool, error)) error {
	var last error
	for {
		ok, err := done()
		if ok {
			return nil
		}
		last = err
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for %s: %w", what, errors.Join(ctx.Err(), last))
		case <-time.After(500 * time.Millisecond):
		}
	}
}

type signIn struct {
	AccessToken string
	User        struct {
		ID string `json:"Id"`
	}
}

func (s *server) signIn(ctx context.Context, user, client, device string) (signIn, string, error) {
	var out signIn
	err := s.call(ctx, http.MethodPost, "/Users/AuthenticateByName", authorization(client, device, ""),
		map[string]string{"Username": user, "Pw": password}, &out)
	return out, authorization(client, device, out.AccessToken), err
}

// setUp completes a new server's wizard and adds the key, users and libraries.
func setUp(ctx context.Context, base string) (*server, error) {
	client, err := outbound.NewClient(outbound.Config{
		Policy: netpolicy.OperatorService, Timeout: time.Minute, BodyCap: 64 << 20,
	})
	if err != nil {
		return nil, err
	}
	s := &server{base: base, http: client}
	steps := []func(context.Context) error{s.ready, s.wizard, s.keyAndUsers, s.libraries}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *server) ready(ctx context.Context) error {
	return poll(ctx, "the server", func() (bool, error) {
		var info struct{ Version string }
		err := s.call(ctx, http.MethodGet, "/System/Info/Public", "", nil, &info)
		if err != nil || info.Version == "" {
			return false, err
		}
		s.version, err = jellyfin.ParseVersion(info.Version)
		return err == nil, err
	})
}

func (s *server) wizard(ctx context.Context) error {
	setup := authorization("setup", "it-setup", "")
	// Reading the first user creates it; the server may need a moment.
	err := poll(ctx, "the setup wizard", func() (bool, error) {
		err := s.call(ctx, http.MethodGet, "/Startup/User", setup, nil, nil)
		return err == nil, err
	})
	if err != nil {
		return fmt.Errorf("is this a new server? %w", err)
	}
	return errors.Join(
		s.call(ctx, http.MethodPost, "/Startup/Configuration", setup,
			map[string]string{"UICulture": "en-US", "MetadataCountryCode": "US", "PreferredMetadataLanguage": "en"}, nil),
		s.call(ctx, http.MethodPost, "/Startup/User", setup, map[string]string{"Name": users[0], "Password": password}, nil),
		s.call(ctx, http.MethodPost, "/Startup/Complete", setup, nil, nil),
	)
}

func (s *server) keyAndUsers(ctx context.Context) error {
	_, admin, err := s.signIn(ctx, users[0], "setup", "it-setup")
	if err != nil {
		return err
	}
	s.admin = admin
	if err := s.call(ctx, http.MethodPost, "/Auth/Keys?app="+appName, admin, nil, nil); err != nil {
		return err
	}
	var keys struct {
		Items []struct{ AccessToken, AppName string }
	}
	if err := s.call(ctx, http.MethodGet, "/Auth/Keys", admin, nil, &keys); err != nil {
		return err
	}
	for _, key := range keys.Items {
		if key.AppName == appName {
			s.apiKey = key.AccessToken
		}
	}
	if s.apiKey == "" {
		return errors.New("no API key was created")
	}
	for _, name := range users[1:] {
		err := s.call(ctx, http.MethodPost, "/Users/New", admin, map[string]string{"Name": name, "Password": password}, nil)
		if err != nil {
			return err
		}
	}
	return nil
}

// noFetchers keeps a library from asking the internet about its synthetic
// files.
func noFetchers() map[string]any {
	var types []map[string]any
	for _, kind := range []string{"Movie", "Series", "Season", "Episode", "MusicArtist", "MusicAlbum", "Audio"} {
		types = append(types, map[string]any{
			"Type": kind, "MetadataFetchers": []string{}, "MetadataFetcherOrder": []string{},
			"ImageFetchers": []string{}, "ImageFetcherOrder": []string{},
		})
	}
	return map[string]any{"LibraryOptions": map[string]any{"TypeOptions": types, "SaveLocalMetadata": false}}
}

// libraries adds one per kind of media and waits for the scan to find it all.
func (s *server) libraries(ctx context.Context) error {
	for _, l := range []struct{ name, kind, dir string }{
		{"Synthetic movies", "movies", "movies"}, {"Synthetic shows", "tvshows", "shows"}, {"Synthetic music", "music", "music"}, {"Synthetic books", "books", "books"},
	} {
		query := url.Values{"name": {l.name}, "collectionType": {l.kind}, "paths": {"/media/" + l.dir}, "refreshLibrary": {"false"}}
		err := s.call(ctx, http.MethodPost, "/Library/VirtualFolders?"+query.Encode(), s.admin, noFetchers(), nil)
		if err != nil {
			return err
		}
	}
	if err := s.call(ctx, http.MethodPost, "/Library/Refresh", s.admin, nil, nil); err != nil {
		return err
	}
	return poll(ctx, "the library scan", func() (bool, error) {
		found, err := s.items(ctx)
		// A duration is known once the file has been probed.
		unprobed := slices.ContainsFunc(found, func(i item) bool { return i.RunTimeTicks == 0 })
		return len(found) == 6 && !unprobed, err
	})
}

type item struct {
	ID           string `json:"Id"`
	Name         string
	Type         string
	RunTimeTicks int64
}

// items are the playable items: three movies, an episode, a track and an
// audiobook.
func (s *server) items(ctx context.Context) ([]item, error) {
	var page struct{ Items []item }
	err := s.call(ctx, http.MethodGet, "/Items?recursive=true&includeItemTypes=Movie,Episode,Audio,AudioBook", s.admin, nil, &page)
	return page.Items, err
}

func (s *server) item(t *testing.T, name string) item {
	t.Helper()
	found, err := s.items(t.Context())
	i := slices.IndexFunc(found, func(i item) bool { return i.Name == name })
	if err != nil || i < 0 {
		t.Fatalf("no item %q: %v %+v", name, err, found)
	}
	return found[i]
}

const (
	smallMovie = "Synthetic Movie (2020)"
	largeMovie = "Synthetic Feature (2021)"
)

var (
	shared   *server
	setUpErr error
)

func TestMain(m *testing.M) {
	base := os.Getenv("TALLYFIN_IT_URL")
	if base == "" {
		fmt.Fprintln(os.Stderr, "TALLYFIN_IT_URL names no server; see doc.go")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	shared, setUpErr = setUp(ctx, base)
	cancel()
	if setUpErr != nil {
		fmt.Fprintln(os.Stderr, "setting up the server:", setUpErr)
		os.Exit(1)
	}
	os.Exit(m.Run())
}
