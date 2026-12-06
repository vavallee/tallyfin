package ingest_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/redact"
)

const document = `{"Id":"s1","UserId":"u1","DeviceId":"d1","RemoteEndPoint":"192.0.2.7",
	"Capabilities":{"PlayableMediaTypes":["Video"],"DeviceProfile":{"Name":"profile-bulk"}},
	"AdditionalUsers":[{"UserId":"u2","UserName":"kept-guest"},{"UserId":"u3","UserName":"private-guest"}],
	"NowPlayingQueue":[{"Id":"queued-item"}],"NowPlayingQueueFullItems":[{"Name":"queued name"}],
	"NowViewingItem":{"Name":"viewed name"},
	"NowPlayingItem":{"Name":"A film","IndexNumber":0,
		"Path":"http://media.invalid/live?api_key=sekrit-in-a-url&x=1"},
	"PlayState":{"PositionTicks":9007199254740993},
	"Nested":[{"AccessToken":"sekrit-by-name","Password":"sekrit-too"}]}`

func clean(t *testing.T, raw string, rules ingest.Rules) string {
	t.Helper()
	out, err := ingest.Clean(json.RawMessage(raw), rules)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestRawPayload_NoSecretAndNoDeviceProfile(t *testing.T) {
	got := clean(t, document, ingest.Rules{KeepAddresses: true})

	for _, absent := range []string{
		"DeviceProfile", "profile-bulk", "sekrit", "NowPlayingQueue", "queued", "NowViewingItem", "viewed name",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("%q is stored: %s", absent, got)
		}
	}
	// What was sent otherwise is kept as sent, large numbers and zeros included.
	for _, kept := range []string{
		`"RemoteEndPoint":"192.0.2.7"`, `"PositionTicks":9007199254740993`, `"IndexNumber":0`, `"A film"`,
		`"PlayableMediaTypes"`, "kept-guest", "private-guest",
	} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q is gone: %s", kept, got)
		}
	}
}

func TestRawPayload_EverySecretNameIsRemoved(t *testing.T) {
	for _, name := range redact.Names() {
		got := clean(t, `{"Id":"s1","Deeper":{"`+strings.ToUpper(name)+`":"hunter-value"}}`, ingest.Rules{})

		if strings.Contains(got, "hunter-value") {
			t.Errorf("%s is stored: %s", name, got)
		}
	}
}

func TestRawPayload_WithoutAddressesAndExcludedUsers(t *testing.T) {
	got := clean(t, document, ingest.Rules{ExcludedUsers: map[string]bool{"u3": true}})

	if strings.Contains(got, "192.0.2.7") || strings.Contains(got, "RemoteEndPoint") ||
		strings.Contains(got, "private-guest") || strings.Contains(got, `"u3"`) || !strings.Contains(got, "kept-guest") {
		t.Errorf("%s", got)
	}
}

// PostgreSQL stores no NUL, and a client names its own device.
func TestRawPayload_NoNULCharacter(t *testing.T) {
	got := clean(t, `{"Id":"s1","DeviceName":"a\u0000b","K\u0000":["\u0000"]}`, ingest.Rules{})

	if strings.Contains(got, `\u0000`) || !strings.Contains(got, `"ab"`) {
		t.Errorf("%s", got)
	}
}

func TestRawPayload_TheSameDocumentCleansToTheSameBytes(t *testing.T) {
	a := clean(t, `{"Id":"s1","UserId":"u1"}`, ingest.Rules{})
	b := clean(t, `{"UserId":"u1", "Id":"s1"}`, ingest.Rules{})

	if a != b {
		t.Errorf("%s != %s", a, b)
	}
}

func TestRawPayload_RefusesWhatIsNotAnObject(t *testing.T) {
	for _, raw := range []string{"", "[]", `"text"`, "{"} {
		if _, err := ingest.Clean(json.RawMessage(raw), ingest.Rules{}); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
}
