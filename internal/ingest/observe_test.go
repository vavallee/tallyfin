package ingest_test

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

func TestObserve_ReadsWhatTheRulesUse(t *testing.T) {
	checkIn := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)

	got := ingest.Observe([]jellyfin.Session{{
		ID: "s", UserID: "u", DeviceID: "d", LastPlaybackCheckIn: checkIn,
		AdditionalUsers: []jellyfin.SessionUser{{UserID: "u2"}},
		NowPlayingItem:  &jellyfin.Item{ID: "i", Type: "Video", ExtraType: "BehindTheScenes", RunTimeTicks: 600_000_000},
		PlayState:       jellyfin.PlayState{PositionTicks: 10_000_000, IsPaused: true},
	}, {ID: "idle"}})

	want := play.Session{
		ID: "s", UserID: "u", DeviceID: "d", CheckIn: checkIn, Position: time.Second, Paused: true,
		AdditionalUserIDs: []string{"u2"},
	}
	item := play.Item{ID: "i", Type: "Video", ExtraType: "BehindTheScenes", Runtime: time.Minute}
	if len(got) != 2 || got[0].Item == nil || !reflect.DeepEqual(*got[0].Item, item) || got[1].Item != nil {
		t.Fatalf("%+v", got)
	}
	got[0].Item = nil
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("%+v", got[0])
	}
}

func TestObserve_TicksOutsideADurationAreBounded(t *testing.T) {
	got := ingest.Observe([]jellyfin.Session{{
		NowPlayingItem: &jellyfin.Item{RunTimeTicks: math.MaxInt64},
		PlayState:      jellyfin.PlayState{PositionTicks: -5},
	}})

	if got[0].Position != 0 || got[0].Item.Runtime <= 0 {
		t.Errorf("%+v %+v", got[0], got[0].Item)
	}
}

func TestObserve_ReadsWhatIsStreamed(t *testing.T) {
	audio, subtitle := 1, -1
	programStart := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)

	got := ingest.Observe([]jellyfin.Session{{
		ID: "s", RemoteEndPoint: "192.0.2.1",
		PlayState: jellyfin.PlayState{PlayMethod: "Transcode", MediaSourceID: "m", AudioStreamIndex: &audio, SubtitleStreamIndex: &subtitle},
		TranscodingInfo: &jellyfin.Transcoding{
			Container: "ts", VideoCodec: "h264", AudioCodec: "aac", IsVideoDirect: true, IsAudioDirect: true,
			Bitrate: 5, Width: 6, Height: 7, AudioChannels: 2, Framerate: 30, CompletionPercentage: 9,
			HardwareAcceleration: "qsv", Reasons: jellyfin.TranscodeReasons{"ContainerNotSupported"},
		},
		NowPlayingItem: &jellyfin.Item{
			ID: "c", Name: "One", ChannelNumber: "1", Container: "mkv",
			CurrentProgram: &jellyfin.Item{ID: "p", Name: "News", StartDate: &programStart},
			MediaSources:   []jellyfin.MediaSource{{ID: "m", Bitrate: 100}, {ID: "unknown"}},
			MediaStreams: []jellyfin.MediaStream{{
				Index: 3, Type: "Audio", Codec: "ac3", Profile: "p", Language: "eng", Title: "t", ChannelLayout: "5.1",
				Channels: 6, BitRate: 640, VideoRangeType: "SDR", AudioSpatialFormat: "None", Level: 4, AverageFrameRate: 24,
				Width: 1, Height: 2, BitDepth: 8, IsDefault: true, IsForced: true, IsExternal: true,
			}},
		},
	}})[0]

	wantTranscode := &play.Transcode{
		Container: "ts", VideoCodec: "h264", AudioCodec: "aac", VideoDirect: true, AudioDirect: true,
		Bitrate: 5, Width: 6, Height: 7, AudioChannels: 2, Framerate: 30, CompletionPercentage: 9,
		HardwareAcceleration: "qsv", Reasons: []string{"ContainerNotSupported"},
	}
	wantStream := play.Stream{
		Index: 3, Kind: "Audio", Codec: "ac3", Profile: "p", Language: "eng", Title: "t", ChannelLayout: "5.1",
		Channels: 6, Bitrate: 640, VideoRangeType: "SDR", SpatialFormat: "None", Level: 4, FrameRate: 24,
		Width: 1, Height: 2, BitDepth: 8, Default: true, Forced: true, External: true,
	}
	if got.RemoteAddress != "192.0.2.1" || got.PlayMethod != "Transcode" || got.MediaSourceID != "m" ||
		*got.AudioIndex != 1 || *got.SubtitleIndex != -1 || !reflect.DeepEqual(got.Transcode, wantTranscode) {
		t.Errorf("%+v %+v", got, got.Transcode)
	}
	item := got.Item
	if item.Container != "mkv" || item.Name != "One" || item.ChannelNumber != "1" ||
		!reflect.DeepEqual(item.Streams, []play.Stream{wantStream}) ||
		!reflect.DeepEqual(item.SourceBitrates, map[string]int64{"m": 100}) ||
		*item.Program != (play.Program{ID: "p", Title: "News", Start: programStart}) {
		t.Errorf("%+v %+v", item, item.Program)
	}
}
