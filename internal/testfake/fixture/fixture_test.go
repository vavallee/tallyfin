package fixture_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vavallee/tallyfin/internal/testfake/fixture"
)

// What a real server might send; every value here is invented.
const recorded = `[{
  "Id": "9f8e7d6c5b4a39281706f5e4d3c2b1a0",
  "UserName": "Marguerite",
  "UserId": "1234567890abcdef1234567890abcdef",
  "DeviceName": "Marguerite's iPad",
  "Client": "Jellyfin Web",
  "ApplicationVersion": "10.10.7.1",
  "RemoteEndPoint": "10.20.30.40",
  "LastActivityDate": "2026-05-01T21:30:00+02:00",
  "IsActive": true,
  "NovelField": "private-novel",
  "AccessToken": "private-token-value",
  "NowPlayingItem": {"Name": "Home Video 1998", "Path": "/mnt/family/video.mkv", "RunTimeTicks": 600,
    "ImageTags": {"Primary": "0f1e2d3c4b5a69788796a5b4c3d2e1f0"}, "ProviderIds": {"Imdb": "tt1234567"}},
  "PlayState": {"PositionTicks": 100, "PlayMethod": "DirectPlay", "Whatever": 1}
}]`

func redacted(t *testing.T, r *fixture.Redactor, document string) (string, []string) {
	t.Helper()
	clean, dropped, err := r.Redact([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	return string(clean), dropped
}

func TestRedactor_DropsEveryFieldNotOnAllowlist(t *testing.T) {
	clean, dropped := redacted(t, fixture.NewRedactor(), recorded)

	for _, gone := range []string{"NovelField", "private-novel", "private-token", "ProviderIds", "tt1234567", "Whatever"} {
		if strings.Contains(clean, gone) {
			t.Errorf("%s survived:\n%s", gone, clean)
		}
	}
	want := []string{"NovelField", "NowPlayingItem.ProviderIds", "PlayState.Whatever"}
	if !slices.Equal(dropped, want) {
		t.Errorf("dropped %v, want %v", dropped, want)
	}
}

func TestRedactor_ReplacesIdentifyingValuesAndKeepsShape(t *testing.T) {
	clean, _ := redacted(t, fixture.NewRedactor(), recorded)

	for _, gone := range []string{"Marguerite", "9f8e7d", "123456789", "10.20.30.40", "+02:00", "Home Video", "/mnt/family", "0f1e2d"} {
		if strings.Contains(clean, gone) {
			t.Errorf("%s survived:\n%s", gone, clean)
		}
	}
	var got []struct {
		UserName, Client, ApplicationVersion, RemoteEndPoint, LastActivityDate string
		IsActive                                                               bool
		PlayState                                                              struct {
			PositionTicks int
			PlayMethod    string
		}
	}
	if err := json.Unmarshal([]byte(clean), &got); err != nil {
		t.Fatal(err)
	}
	s := got[0]
	if s.UserName != fixture.UserName(0) || s.Client != "Jellyfin Web" || s.ApplicationVersion != "10.10.7.1" ||
		s.RemoteEndPoint != "192.0.2.1" || s.LastActivityDate != "2026-05-01T19:30:00Z" || !s.IsActive ||
		s.PlayState.PositionTicks != 100 || s.PlayState.PlayMethod != "DirectPlay" {
		t.Errorf("%+v", s)
	}
	if found := fixture.ScanDocument("x.json", []byte(clean)); len(found) != 0 {
		t.Errorf("the scanner refuses the redactor's own output: %v", found)
	}
}

// Cross-references between documents of one recording must still line up.
func TestRedactor_SameValueSameReplacement(t *testing.T) {
	r := fixture.NewRedactor()
	first, _ := redacted(t, r, `{"UserId":"aaaa1111","UserName":"x"}`)
	second, _ := redacted(t, r, `{"UserId":"bbbb2222","UserName":"y"}`)
	again, _ := redacted(t, r, `{"UserId":"aaaa1111","UserName":"x"}`)

	if first != again || first == second {
		t.Errorf("%s / %s / %s", first, second, again)
	}
}

func TestRedactor_AddressesInEveryForm(t *testing.T) {
	r := fixture.NewRedactor()

	clean, _ := redacted(t, r, `{"RemoteEndPoint":"10.1.1.1:5000","LocalAddress":"https://nas.home.arpa:8920/jf",
		"LocalNetworkSubnets":["192.168.7.0/24","fd12:3456::/48"],"KnownProxies":["172.20.0.5","proxy.lan"]}`)

	for _, gone := range []string{"10.1.1.1", "nas.home", "192.168", "fd12", "172.20", "proxy.lan"} {
		if strings.Contains(clean, gone) {
			t.Errorf("%s survived: %s", gone, clean)
		}
	}
	if found := fixture.ScanDocument("x.json", []byte(clean)); len(found) != 0 {
		t.Errorf("%v: %s", found, clean)
	}
}

func refused(t *testing.T, document string) {
	t.Helper()
	found := fixture.ScanDocument("x.json", []byte(document))
	if len(found) == 0 {
		t.Errorf("accepted %s", document)
		return
	}
	var values map[string]any
	_ = json.Unmarshal([]byte(document), &values)
	for _, value := range values {
		if text, ok := value.(string); ok && len(text) > 6 && strings.Contains(found[0].String(), text) {
			t.Errorf("the finding repeats the value: %s", found[0])
		}
	}
}

func TestScanner_RejectsNonDocumentationAddress(t *testing.T) {
	for _, document := range []string{
		`{"RemoteEndPoint":"10.0.0.1"}`, `{"RemoteEndPoint":"8.8.8.8:443"}`, `{"RemoteEndPoint":"fe80::1"}`,
		`{"Client":"seen at 192.168.1.4"}`, `{"LocalNetworkSubnets":["172.16.0.0/12"]}`,
		`{"LocalAddress":"http://media.lan:8096"}`,
	} {
		refused(t, document)
	}
	for _, document := range []string{
		`{"RemoteEndPoint":"192.0.2.7"}`, `{"RemoteEndPoint":"[2001:db8::5]:80"}`, `{"RemoteEndPoint":"203.0.113.9:1"}`,
		`{"LocalAddress":"http://jellyfin.example.invalid:8096"}`, `{"ApplicationVersion":"10.10.7.1"}`,
	} {
		if found := fixture.ScanDocument("x.json", []byte(document)); len(found) != 0 {
			t.Errorf("%s: %v", document, found)
		}
	}
}

func TestScanner_RejectsTokenShapedValue(t *testing.T) {
	// Made-up values, split so that no scanner reads one here.
	hex := "4f3a9c1e7b2d" + "8056a1f4c9e3b7d20615"
	for _, document := range []string{
		`{"Client":"` + hex + `"}`, `{"Client":"x Token=\"abc\""}`, `{"Client":"?api_key=abcd"}`,
		`{"Client":"Ab3dEf6hIj9kLm2nOp5q"}`, `{"Client":"0f8fad5b-d9cb-469f-a165-70867728950e"}`,
		`{"AccessToken":"x"}`, `{"Id":"` + hex + `"}`,
	} {
		refused(t, document)
	}
}

func TestScanner_RejectsRealLookingNamesAndUnknownFields(t *testing.T) {
	for _, document := range []string{
		`{"UserName":"Marguerite"}`, `{"DeviceName":"Den TV"}`, `{"Path":"/home/someone/x.mkv"}`,
		`{"LastActivityDate":"2026-05-01T21:30:00+02:00"}`, `{"Client":"me@example.org"}`,
		`{"NovelField":1}`, `not json`,
	} {
		refused(t, document)
	}
}

func TestScan_ChecksEveryFileOfATree(t *testing.T) {
	tree := fstest.MapFS{
		"10.10/a.json": {Data: []byte(`{"IsActive":true}`)},
		"README.md":    {Data: []byte("how these were made")},
		"12.4/b.json":  {Data: []byte(`{"UserName":"Marguerite"}`)},
		"12.4/raw.log": {Data: []byte("anything")},
	}

	found, err := fixture.Scan(tree)

	var files []string
	for _, f := range found {
		files = append(files, f.File)
	}
	if err != nil || !slices.Equal(files, []string{"12.4/b.json", "12.4/raw.log"}) {
		t.Errorf("%v %v", found, err)
	}
}

// Every committed fixture in the tree, wherever its testdata directory is.
func TestRepository_FixturesAreClean(t *testing.T) {
	root := "../../.."
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() || filepath.Base(path) != "jellyfin" || filepath.Base(filepath.Dir(path)) != "testdata" {
			return err
		}
		found, err := fixture.Scan(os.DirFS(path))
		for _, f := range found {
			t.Errorf("%s/%s", path, f)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRecorder_WritesOnlyRedactedDocuments(t *testing.T) {
	dir := t.TempDir()
	r := fixture.NewRecorder(dir)
	for _, err := range []error{
		r.Response("GET /Sessions", 200, []byte(recorded)),
		r.Response("GET /Sessions", 200, []byte(`[]`)),
		r.Response("GET /System/Info/Public", 503, []byte("<html>Marguerite's server at 10.0.0.1</html>")),
		r.Message([]byte(`{"MessageType":"ForceKeepAlive","Data":60}`)),
		r.Message([]byte(`{"MessageType":"Sessions","Data":` + recorded + `}`)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	dropped, err := r.Close()
	entries, readErr := os.ReadDir(dir)
	if err != nil || readErr != nil {
		t.Fatal(err, readErr)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
		body, err := os.ReadFile(filepath.Join(dir, e.Name())) // #nosec G304 -- a file this test wrote
		if err != nil || strings.Contains(string(body), "Marguerite") || strings.Contains(string(body), "10.0.0.1") {
			t.Errorf("%s: %v\n%s", e.Name(), err, body)
		}
	}
	want := []string{
		"get-sessions.200.2.json", "get-sessions.200.json", "get-system-info-public.503.json", "websocket.json",
	}
	found, scanErr := fixture.Scan(os.DirFS(dir))
	if !slices.Equal(names, want) || len(found) != 0 || scanErr != nil || !slices.Contains(dropped, "NovelField") {
		t.Errorf("%v %v %v %v", names, found, scanErr, dropped)
	}
}

// A fixture must be able to show whether a server sent a credential, and the
// starting-up answer, whose names are in lower case.
func TestRedactor_KeepsThatACredentialWasSentAndTheStartupAnswer(t *testing.T) {
	document := `{"AccessToken":"not-a-real-token","Items":[{"AccessToken":""}],
		"version":"12.4.0","id":"0123456789abcdef0123456789abcdef","startupWizardCompleted":false,
		"serverName":"Marguerite","localAddress":"http://10.0.0.1:8096","productName":"Jellyfin Server","operatingSystem":""}`

	clean, dropped, err := fixture.NewRedactor().Redact([]byte(document))

	var got map[string]any
	if err != nil || len(dropped) != 0 || json.Unmarshal(clean, &got) != nil {
		t.Fatalf("%v %v %s", err, dropped, clean)
	}
	if got["AccessToken"] != "redacted" || got["version"] != "12.4.0" || got["id"] != fixture.ID(1) ||
		got["startupWizardCompleted"] != false || strings.Contains(string(clean), "Marguerite") || strings.Contains(string(clean), "10.0.0.1") {
		t.Errorf("%s", clean)
	}
	if found := fixture.ScanDocument("x.json", clean); len(found) != 0 {
		t.Errorf("%v", found)
	}
	if found := fixture.ScanDocument("x.json", []byte(`{"AccessToken":"abc"}`)); len(found) != 1 {
		t.Errorf("a credential passed: %v", found)
	}
}

// A recording of a client is a timeline of the server's sessions and what the
// client reported.
func TestRedactor_KeepsAClientTimeline(t *testing.T) {
	document := `{"Items":[{"At":250,"Action":"audio-german","Sessions":[{"Client":"Jellyfin Web"}]}],
		"Reports":[{"At":300,"Action":"audio-german","Route":"Playing/Progress","EventName":"timeupdate","PlaySessionId":"0123abcd"}]}`

	clean, dropped, err := fixture.NewRedactor().Redact([]byte(document))

	if err != nil || len(dropped) != 0 {
		t.Fatalf("%v %v", err, dropped)
	}
	for _, kept := range []string{`"audio-german"`, `"Playing/Progress"`, `"timeupdate"`, `"Jellyfin Web"`} {
		if !strings.Contains(string(clean), kept) {
			t.Errorf("%s is gone: %s", kept, clean)
		}
	}
}
