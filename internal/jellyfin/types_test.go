package jellyfin_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	fake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

const one = `[{"Id":"00000000000000000000000000000001",
	"PlayState":{"PlayMethod":"BeamedOver","SubtitleStreamIndex":0},
	"TranscodingInfo":{"HardwareAccelerationType":%s,"TranscodeReasons":%s},
	"AFieldFromTheFuture":{"a":1}}]`

func decodeOne(t *testing.T, acceleration, reasons string) jellyfin.Session {
	t.Helper()
	got, err := jellyfin.DecodeSessions([]byte(fmt.Sprintf(one, acceleration, reasons)))
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	return got[0]
}

func TestDecode_UnknownEnumPreserved(t *testing.T) {
	s := decodeOne(t, `"QuantumLeap"`, `["VideoCodecNotSupported","MoonPhaseNotSupported"]`)

	if s.PlayState.PlayMethod != "BeamedOver" || s.TranscodingInfo.HardwareAcceleration != "QuantumLeap" ||
		!slices.Equal(s.TranscodingInfo.Reasons, jellyfin.TranscodeReasons{"VideoCodecNotSupported", "MoonPhaseNotSupported"}) {
		t.Errorf("%+v %+v", s.PlayState, s.TranscodingInfo)
	}
	if s.PlayState.AudioStreamIndex != nil || s.PlayState.SubtitleStreamIndex == nil || *s.PlayState.SubtitleStreamIndex != 0 {
		t.Error("track 0 and no track are not told apart")
	}
	var raw map[string]any
	if err := json.Unmarshal(s.Raw, &raw); err != nil || raw["AFieldFromTheFuture"] == nil {
		t.Errorf("raw %s", s.Raw)
	}
}

func TestDecode_ReasonsAsOneString(t *testing.T) {
	cases := map[string]jellyfin.TranscodeReasons{
		`"ContainerNotSupported, AudioCodecNotSupported"`: {"ContainerNotSupported", "AudioCodecNotSupported"},
		`""`:   nil,
		`null`: nil,
	}
	for raw, want := range cases {
		if got := decodeOne(t, `"none"`, raw).TranscodingInfo.Reasons; !slices.Equal(got, want) {
			t.Errorf("%s = %v", raw, got)
		}
	}
}

func TestDecode_HardwareAccelerationTypeCasing(t *testing.T) {
	for _, sent := range []string{`"vaapi"`, `"VAAPI"`, `"Vaapi"`} {
		if got := decodeOne(t, sent, `[]`).TranscodingInfo.HardwareAcceleration; got != "vaapi" {
			t.Errorf("%s = %q", sent, got)
		}
	}
	if got := decodeOne(t, `"VideoToolbox"`, `[]`).TranscodingInfo.HardwareAcceleration; got != "videotoolbox" {
		t.Errorf("VideoToolbox = %q", got)
	}
}

func TestDecode_VersionStringWithoutLeading10(t *testing.T) {
	cases := map[string]jellyfin.Version{
		"10.10.7": {Major: 10, Minor: 10, Patch: 7}, "12.4.0": {Major: 12, Minor: 4},
		"12.0": {Major: 12}, "10.11.0-rc1": {Major: 10, Minor: 11}, "10.10.7.0": {Major: 10, Minor: 10, Patch: 7},
	}
	for raw, want := range cases {
		got, err := jellyfin.ParseVersion(raw)
		if err != nil || got != want {
			t.Errorf("%s = %+v, %v", raw, got, err)
		}
	}
	for _, bad := range []string{"", "12", "ten.11", "10.-1.0", "10..1"} {
		if got, err := jellyfin.ParseVersion(bad); err == nil {
			t.Errorf("%q = %+v", bad, got)
		}
	}
	newer, older := jellyfin.Version{Major: 12}, jellyfin.Version{Major: 10, Minor: 9}
	if !newer.AtLeast(10, 10) || older.AtLeast(10, 10) || !older.AtLeast(10, 9) {
		t.Error("ordering")
	}
}

func FuzzDecodeSessions(f *testing.F) {
	server := fake.New(fake.Options{State: full()})
	document, err := server.Document("GET /Sessions")
	server.Close()
	if err != nil {
		f.Fatal(err)
	}
	for _, seed := range [][]byte{document, []byte(`[]`), []byte(`null`), []byte(`[null]`), []byte(`[{"Id":"a","TranscodingInfo":{"TranscodeReasons":7}}]`)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		sessions, err := jellyfin.DecodeSessions(data)
		if err != nil && sessions != nil {
			t.Error("sessions and an error")
		}
		if err == nil && sessions == nil {
			t.Error("neither")
		}
		for _, s := range sessions {
			if s.ID == "" || !json.Valid(s.Raw) {
				t.Errorf("accepted %+v", s)
			}
		}
	})
}
