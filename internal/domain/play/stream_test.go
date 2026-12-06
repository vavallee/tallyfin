package play_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

func ptr[T any](v T) *T { return &v }

// film is a movie with one video, two audio and two subtitle tracks.
func film() *play.Item {
	item := movie("a")
	item.Container = "mkv"
	item.Streams = []play.Stream{
		{Index: 0, Kind: "Video", Codec: "hevc", Width: 3840, Height: 2160, FrameRate: 24, Bitrate: 20_000_000, VideoRangeType: "HDR10", BitDepth: 10},
		{Index: 1, Kind: "Audio", Codec: "truehd", Language: "eng", Channels: 8, ChannelLayout: "7.1", Bitrate: 3_000_000, SpatialFormat: "DolbyAtmos"},
		{Index: 2, Kind: "Audio", Codec: "ac3", Language: "deu", Channels: 6, Bitrate: 640_000},
		{Index: 3, Kind: "Subtitle", Codec: "subrip", Language: "eng", External: true},
		{Index: 4, Kind: "Subtitle", Codec: "pgssub", Language: "deu"},
	}
	return item
}

// direct is a session playing film directly with the first audio track.
func direct(checkIn time.Duration) play.Session {
	out := watching(film(), checkIn, checkIn)
	out.PlayMethod, out.MediaSourceID = "DirectPlay", "source-1"
	out.AudioIndex, out.SubtitleIndex = ptr(1), ptr(-1)
	return out
}

// transcoding is direct, turned into a transcode of the audio only.
func transcoding(checkIn time.Duration) play.Session {
	out := direct(checkIn)
	out.PlayMethod = "Transcode"
	out.Transcode = &play.Transcode{
		Container: "ts", VideoCodec: "hevc", AudioCodec: "aac", VideoDirect: true,
		Bitrate: 12_000_000, AudioChannels: 2, Framerate: 48, CompletionPercentage: 5,
		HardwareAcceleration: "vaapi", Reasons: []string{"AudioCodecNotSupported"},
	}
	return out
}

func (tl *timeline) changes() (out []*play.StreamChange) {
	for _, e := range tl.events {
		if e.Kind == play.Restreamed {
			out = append(out, e.Change)
		}
	}
	return out
}

func (tl *timeline) segment() play.Segment {
	tl.t.Helper()
	if len(tl.state.Open) != 1 {
		tl.t.Fatalf("open: %+v", tl.state.Open)
	}
	return tl.state.Open[0].Segment
}

func TestL15_APlayOpensWithItsFirstSegment(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(s, direct(0))

	got := tl.segment()
	want := play.SourceStream{
		Index: 0, Codec: "hevc", Width: ptr(3840), Height: ptr(2160), FrameRate: ptr(24.0),
		Bitrate: ptr(int64(20_000_000)), VideoRangeType: "HDR10", BitDepth: ptr(10),
	}
	if got.Ordinal != 1 || !got.From.Equal(start.Add(s)) || got.PlayMethod != "DirectPlay" || got.Container != "mkv" ||
		got.Video == nil || got.Video.Decision != play.DirectPlay || !reflect.DeepEqual(*got.Video.Source, want) ||
		got.Audio.Source.Language != "eng" || got.Subtitle.Decision != play.NoStream {
		t.Errorf("%+v video %+v", got, got.Video)
	}
	if tl.state.Open[0].InitialPlayMethod != "DirectPlay" || len(tl.changes()) != 0 {
		t.Errorf("%+v", tl.state.Open[0])
	}
}

func TestL15_AnAudioTrackSwitchStartsASegmentAndAnnouncesIt(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, direct(0))
	switched := transcoding(10 * s)
	switched.AudioIndex = ptr(2)

	tl.pushed(10*s, switched)

	changes := tl.changes()
	if len(changes) != 1 {
		t.Fatalf("%d changes", len(changes))
	}
	got := changes[0]
	if got.Cause != play.CauseAudio || !got.At.Equal(start.Add(10*s)) || got.Position != 10*s || !got.DecisionChanged ||
		got.Previous.Ordinal != 1 || got.Previous.Audio.Source.Language != "eng" {
		t.Errorf("%+v", got)
	}
	if now := tl.segment(); now.Ordinal != 2 || !now.From.Equal(start.Add(10*s)) || now.Audio.Source.Language != "deu" {
		t.Errorf("%+v", now)
	}
	want := play.FieldChange{Field: "audio_track", Before: "1", After: "2"}
	if !contains(got.Fields, want) || !contains(got.Fields, play.FieldChange{Field: "play_method", Before: "DirectPlay", After: "Transcode"}) {
		t.Errorf("%+v", got.Fields)
	}
}

func contains(fields []play.FieldChange, want play.FieldChange) bool {
	for _, f := range fields {
		if f == want {
			return true
		}
	}
	return false
}

func TestL15_ATrackSwitchWithoutANewDecisionIsNotAnnounced(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, direct(0))
	switched := direct(10 * s)
	switched.AudioIndex = ptr(2)

	tl.pushed(10*s, switched)

	if got := tl.changes(); len(got) != 1 || got[0].Cause != play.CauseAudio || got[0].DecisionChanged {
		t.Errorf("%+v", got)
	}
}

func TestL15_Causes(t *testing.T) {
	cases := map[play.ChangeCause]func(*play.Session){
		play.CauseSubtitle:    func(x *play.Session) { x.SubtitleIndex = ptr(3) },
		play.CauseMediaSource: func(x *play.Session) { x.MediaSourceID = "source-2" },
		play.CausePlayMethod:  func(x *play.Session) { x.PlayMethod = "DirectStream" },
	}
	for cause, change := range cases {
		tl := newTimeline(t)
		tl.pushed(0, direct(0))
		next := direct(10 * s)
		change(&next)

		tl.pushed(10*s, next)

		if got := tl.changes(); len(got) != 1 || got[0].Cause != cause {
			t.Errorf("%s: %+v", cause, got)
		}
	}
	tl := newTimeline(t)
	tl.pushed(0, transcoding(0))
	smaller := transcoding(10 * s)
	smaller.Transcode.VideoDirect, smaller.Transcode.VideoCodec = false, "h264"

	tl.pushed(10*s, smaller)

	if got := tl.changes(); len(got) != 1 || got[0].Cause != play.CauseTranscode || !got[0].DecisionChanged {
		t.Errorf("%+v", got)
	}
}

// The bitrate and the speed of a running transcode move with every report.
func TestL15_MovingFiguresMakeNoSegment(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, transcoding(0))
	later := transcoding(10 * s)
	later.Transcode.Bitrate, later.Transcode.Framerate, later.Transcode.CompletionPercentage = 11_000_000, 72, 20

	tl.pushed(10*s, later)

	if len(tl.changes()) != 0 {
		t.Errorf("%+v", tl.changes()[0])
	}
	now := tl.state.Open[0].Now
	if now.Position != 10*s || *now.Bitrate != 11_000_000 || *now.DerivedSpeed != 3 || *now.TranscodeProgress != 20 {
		t.Errorf("%+v", now)
	}
}

func TestL15_AMissingTranscodeReportIsNotAChange(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, transcoding(0))
	silent := transcoding(10 * s)
	silent.Transcode = nil

	tl.pushed(10*s, silent)

	if len(tl.changes()) != 0 || tl.segment().Audio.Decision != play.Transcoded {
		t.Errorf("%+v", tl.segment())
	}
}

// A transcode whose details arrive late was already announced by its method.
func TestL15_DetailsArrivingLaterAreNotAnnounced(t *testing.T) {
	tl := newTimeline(t)
	bare := transcoding(0)
	bare.Transcode = nil
	tl.pushed(0, bare)
	if got := tl.segment(); got.Video.Decision != "" || got.DeliveredContainer != "" {
		t.Fatalf("%+v", got.Video)
	}

	tl.pushed(5*s, transcoding(0))

	if got := tl.changes(); len(got) != 1 || got[0].DecisionChanged || got[0].Cause != play.CauseTranscode {
		t.Errorf("%+v", got)
	}
}

func TestL13_ARejoinRecordsTheRestart(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, direct(0))
	tl.pushed(5*s, idle())

	tl.pushed(10*s, direct(0))

	got := tl.changes()
	if len(got) != 1 || got[0].Cause != play.CauseRejoin || got[0].DecisionChanged || tl.segment().Ordinal != 2 {
		t.Errorf("%+v", got)
	}
}

// A segment never starts after its play ends.
func TestL15_ASegmentStartsWithinItsPlay(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, direct(0))
	changed := direct(0)
	changed.PlayMethod = "DirectStream"
	tl.pushed(3*m, changed)

	tl.pushed(4*m, idle())

	got := tl.only()
	if got.Segment.From.After(got.StoppedAt) {
		t.Errorf("segment from %v, stopped %v", got.Segment.From, got.StoppedAt)
	}
}

func TestDerive_BurnInFromTranscodeReasons(t *testing.T) {
	cases := map[string]struct {
		videoDirect bool
		reason      string
		subtitle    int
		want        play.Decision
		derived     bool
	}{
		"burnt in":        {false, "SubtitleCodecNotSupported", 4, play.BurnIn, true},
		"video untouched": {true, "SubtitleCodecNotSupported", 4, "", false},
		"another reason":  {false, "VideoCodecNotSupported", 4, "", false},
		"no subtitle":     {false, "SubtitleCodecNotSupported", -1, play.NoStream, false},
	}
	for name, c := range cases {
		tl := newTimeline(t)
		session := transcoding(0)
		session.SubtitleIndex = ptr(c.subtitle)
		session.Transcode.VideoDirect, session.Transcode.Reasons = c.videoDirect, []string{c.reason}

		tl.pushed(0, session)

		got := tl.segment().Subtitle
		if got.Decision != c.want || got.Derived != c.derived {
			t.Errorf("%s: %q derived %v", name, got.Decision, got.Derived)
		}
	}
}

func TestDerive_SubtitleOfADirectPlay(t *testing.T) {
	for index, want := range map[int]play.Decision{3: play.External, 4: play.DirectPlay} {
		tl := newTimeline(t)
		session := direct(0)
		session.SubtitleIndex = ptr(index)

		tl.pushed(0, session)

		if got := tl.segment().Subtitle; got.Decision != want || got.Source.Index != index {
			t.Errorf("%d: %+v", index, got)
		}
	}
}

func TestDerive_HWSettingNeverClaimedAsUsed(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, transcoding(0)) // the video is copied

	got := tl.segment()
	if got.ServerHWSetting != "vaapi" || got.Video.Decision != play.Copy || got.Audio.Decision != play.Transcoded {
		t.Errorf("%+v video %+v", got, got.Video)
	}
}

func TestDerive_DeliveredRangeOnlyWhenDirect(t *testing.T) {
	tl := newTimeline(t)
	tl.pushed(0, direct(0))
	if got := tl.segment(); got.Video.Delivered.VideoRangeType != "HDR10" || got.Audio.Delivered.SpatialFormat != "DolbyAtmos" ||
		got.Video.Delivered.Codec != "hevc" || *got.Audio.Delivered.Channels != 8 {
		t.Errorf("direct: %+v %+v", got.Video.Delivered, got.Audio.Delivered)
	}
	both := transcoding(10 * s)
	both.Transcode.VideoDirect, both.Transcode.VideoCodec, both.Transcode.Width, both.Transcode.Height = false, "h264", 1280, 720

	tl.pushed(10*s, both)

	got := tl.segment()
	if got.Video.Delivered.VideoRangeType != "" || got.Audio.Delivered.SpatialFormat != "" ||
		got.Video.Delivered.Codec != "h264" || *got.Video.Delivered.Width != 1280 || *got.Audio.Delivered.Channels != 2 ||
		got.Video.Source.VideoRangeType != "HDR10" || got.DeliveredContainer != "ts" {
		t.Errorf("transcoded: %+v %+v", got.Video.Delivered, got.Audio.Delivered)
	}
}

func TestDerive_BitrateSaysWhereItCameFrom(t *testing.T) {
	withVersion := film()
	withVersion.SourceBitrates = map[string]int64{"source-1": 25_000_000}
	version := direct(0)
	version.Item = withVersion
	cases := map[string]struct {
		session play.Session
		want    int64
		source  play.BitrateSource
	}{
		"transcode":                 {transcoding(0), 12_000_000, play.FromTranscode},
		"the version's":             {version, 25_000_000, play.FromSource},
		"the selected streams' sum": {direct(0), 23_000_000, play.FromSource},
	}
	for name, c := range cases {
		tl := newTimeline(t)

		tl.pushed(0, c.session)

		got := tl.segment()
		if got.Bitrate == nil || *got.Bitrate != c.want || got.BitrateSource != c.source {
			t.Errorf("%s: %v from %q", name, got.Bitrate, got.BitrateSource)
		}
	}
}

func TestProjection_MissingFieldIsNotReportedNeverZero(t *testing.T) {
	tl := newTimeline(t)
	bare := &play.Item{ID: "a", Type: "Movie", Streams: []play.Stream{
		{Index: 0, Kind: "Video"}, {Index: 1, Kind: "Audio", Bitrate: 128_000},
	}}
	session := watching(bare, 0, 0)
	session.AudioIndex = ptr(7) // not listed

	tl.pushed(0, session)

	got := tl.segment()
	want := play.SourceStream{} // every number nil
	if v := *got.Video.Source; !reflect.DeepEqual(v, want) {
		t.Errorf("video %+v", v)
	}
	// Audio alone would understate a video's bitrate.
	if got.Bitrate != nil || got.BitrateSource != "" || got.Video.Decision != "" || got.Subtitle != nil ||
		got.Audio.Source != nil || got.ServerHWSetting != "" || got.PlayMethod != "" {
		t.Errorf("%+v", got)
	}
	if now := tl.state.Open[0].Now; now.Bitrate != nil || now.DerivedSpeed != nil || now.TranscodeProgress != nil {
		t.Errorf("%+v", now)
	}
}

func TestProjection_AudioOnly(t *testing.T) {
	tl := newTimeline(t)
	item := &play.Item{ID: "a", Type: "Audio", Streams: []play.Stream{{Index: 0, Kind: "Audio", Bitrate: 900_000}}}
	session := watching(item, 0, 0)
	session.AudioIndex = ptr(0)

	tl.pushed(0, session)

	if got := tl.segment(); got.Video != nil || got.Bitrate == nil || *got.Bitrate != 900_000 {
		t.Errorf("%+v", got)
	}
}

func TestLiveTV_ChannelAndProgramme(t *testing.T) {
	tl := newTimeline(t)
	program := &play.Program{ID: "p1", Title: "News", Start: start, End: start.Add(60 * m)}
	channel := &play.Item{ID: "c", Type: "TvChannel", Name: "One", ChannelNumber: "1", Program: program}

	tl.pushed(0, watching(channel, 0, 0))

	got := tl.state.Open[0]
	if got.Live == nil || got.Live.Channel != "One" || got.Live.Number != "1" || *got.Live.Program != *program {
		t.Errorf("%+v", got.Live)
	}
	next := *channel
	next.Program = &play.Program{ID: "p2", Title: "Weather"}

	tl.pushed(10*s, watching(&next, 10*s, 10*s))

	if tl.state.Open[0].Live.Program.ID != "p2" || len(tl.changes()) != 0 {
		t.Errorf("%+v", tl.state.Open[0].Live)
	}
}

func TestProjection_ADirectPlayDeliversTheContainerItHas(t *testing.T) {
	tl := newTimeline(t)

	tl.pushed(0, direct(0))

	if got := tl.segment().DeliveredContainer; got != "mkv" {
		t.Errorf("%q", got)
	}
}
