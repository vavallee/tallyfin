package play

import (
	"cmp"
	"slices"
)

// Jellyfin's play methods.
const (
	methodDirectPlay   = "DirectPlay"
	methodDirectStream = "DirectStream"
	methodTranscode    = "Transcode"
)

// burnInReason is the transcode reason that, with the video re-encoded, says
// the subtitle is drawn into it.
const burnInReason = "SubtitleCodecNotSupported"

// reported is v, or nil for the zero that stands for "not reported".
func reported[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// project reads how s is being streamed.
func project(s Session) Projection {
	out := Projection{PlayMethod: s.PlayMethod, MediaSourceID: s.MediaSourceID, Container: s.Item.Container}
	if s.PlayMethod == methodDirectPlay {
		out.DeliveredContainer = s.Item.Container
	}
	job := s.job()
	if job != nil {
		out.DeliveredContainer = job.Container
		out.ServerHWSetting = job.HardwareAcceleration
		out.TranscodeReasons = slices.Sorted(slices.Values(job.Reasons))
	}
	out.Video = videoTrack(s, job)
	out.Audio = audioTrack(s, job)
	out.Subtitle = subtitleTrack(s, job)
	out.Bitrate, out.BitrateSource = bitrate(s, job)
	return out
}

// job is the transcoding job that applies: a direct play has none, whatever
// the server still reports.
func (s Session) job() *Transcode {
	if s.PlayMethod == methodDirectPlay {
		return nil
	}
	return s.Transcode
}

// stream is the track of kind at index, or the first of the kind when no index
// is given.
func (i Item) stream(kind string, index *int) (Stream, bool) {
	at := slices.IndexFunc(i.Streams, func(st Stream) bool {
		return st.Kind == kind && (index == nil || st.Index == *index)
	})
	if at < 0 {
		return Stream{}, false
	}
	return i.Streams[at], true
}

func source(st Stream) *SourceStream {
	return &SourceStream{
		Index: st.Index, Codec: st.Codec, Profile: st.Profile, Language: st.Language, Title: st.Title,
		ChannelLayout: st.ChannelLayout, VideoRangeType: st.VideoRangeType, SpatialFormat: st.SpatialFormat,
		Level: reported(st.Level), FrameRate: reported(st.FrameRate),
		Channels: reported(st.Channels), Width: reported(st.Width), Height: reported(st.Height),
		BitDepth: reported(st.BitDepth), Bitrate: reported(st.Bitrate),
		Default: st.Default, Forced: st.Forced, External: st.External,
	}
}

// decide is what happens to a video or audio stream: by the job if there is
// one, else by the play method. A transcode with no job says nothing of either
// stream.
func decide(method string, job *Transcode, direct bool) Decision {
	switch {
	case job != nil && !direct:
		return Transcoded
	case method == methodDirectPlay:
		return DirectPlay
	case job != nil || method == methodDirectStream:
		return Copy
	}
	return ""
}

// untouched says the stream's content arrives as it is in the file.
func (d Decision) untouched() bool { return d == DirectPlay || d == Copy }

func videoTrack(s Session, job *Transcode) *Selected {
	st, ok := s.Item.stream("Video", nil)
	if !ok {
		return nil
	}
	out := &Selected{Source: source(st), Decision: decide(s.PlayMethod, job, job != nil && job.VideoDirect)}
	switch {
	case out.Decision.untouched():
		out.Delivered = Delivered{
			Codec: st.Codec, Width: reported(st.Width), Height: reported(st.Height), VideoRangeType: st.VideoRangeType,
		}
	case out.Decision == Transcoded:
		out.Delivered = Delivered{Codec: job.VideoCodec, Width: reported(job.Width), Height: reported(job.Height)}
	}
	return out
}

func audioTrack(s Session, job *Transcode) *Selected {
	st, listed := s.Item.stream("Audio", s.AudioIndex)
	if s.AudioIndex == nil && !listed {
		return nil
	}
	out := &Selected{Decision: decide(s.PlayMethod, job, job != nil && job.AudioDirect)}
	if listed && s.AudioIndex != nil {
		out.Source = source(st)
	}
	switch {
	case out.Decision.untouched() && out.Source != nil:
		out.Delivered = Delivered{Codec: st.Codec, Channels: reported(st.Channels), SpatialFormat: st.SpatialFormat}
	case out.Decision == Transcoded:
		out.Delivered = Delivered{Codec: job.AudioCodec, Channels: reported(job.AudioChannels)}
	}
	return out
}

// subtitleTrack infers what it can: Jellyfin does not reliably say how a
// subtitle is delivered.
func subtitleTrack(s Session, job *Transcode) *Selected {
	switch {
	case s.SubtitleIndex == nil:
		return nil
	case *s.SubtitleIndex < 0:
		return &Selected{Decision: NoStream}
	}
	out := &Selected{}
	st, listed := s.Item.stream("Subtitle", s.SubtitleIndex)
	if listed {
		out.Source = source(st)
	}
	switch {
	case job != nil && !job.VideoDirect && slices.Contains(job.Reasons, burnInReason):
		out.Decision, out.Derived = BurnIn, true
	case s.PlayMethod == methodDirectPlay && listed && st.External:
		out.Decision = External
	case s.PlayMethod == methodDirectPlay && listed:
		out.Decision = DirectPlay
	}
	return out
}

// bitrate estimates the stream's: the job's, else the version's, else the
// selected streams' own.
func bitrate(s Session, job *Transcode) (*int64, BitrateSource) {
	if job != nil && job.Bitrate > 0 {
		return reported(job.Bitrate), FromTranscode
	}
	// A transcode that does not say its bitrate does not have the source's.
	if s.PlayMethod == methodTranscode {
		return nil, ""
	}
	if n := cmp.Or(s.Item.SourceBitrates[s.MediaSourceID], streamsBitrate(s)); n > 0 {
		return &n, FromSource
	}
	return nil, ""
}

// streamsBitrate adds the video's and the selected audio's, and is zero unless
// the one that dominates is known: the video's where there is a video.
func streamsBitrate(s Session) int64 {
	video, hasVideo := s.Item.stream("Video", nil)
	var audio Stream
	if s.AudioIndex != nil {
		audio, _ = s.Item.stream("Audio", s.AudioIndex)
	}
	if hasVideo && video.Bitrate <= 0 {
		return 0
	}
	return max(video.Bitrate, 0) + max(audio.Bitrate, 0)
}

// gauges reads what changes from one snapshot to the next.
func gauges(s Session, p Projection) Gauges {
	out := Gauges{Position: s.Position, Bitrate: p.Bitrate, BitrateSource: p.BitrateSource}
	job := s.job()
	if job == nil {
		return out
	}
	out.TranscodeProgress = reported(job.CompletionPercentage)
	if video, ok := s.Item.stream("Video", nil); ok && video.FrameRate > 0 && job.Framerate > 0 {
		speed := job.Framerate / video.FrameRate
		out.DerivedSpeed = &speed
	}
	return out
}

func liveChannel(class Class, item Item) *LiveChannel {
	if class != LiveTV {
		return nil
	}
	return &LiveChannel{Channel: item.Name, Number: item.ChannelNumber, Program: item.Program}
}
