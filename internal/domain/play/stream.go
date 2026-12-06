package play

import "time"

// Decision is what happens to one stream on its way to the client. Empty means
// Jellyfin did not report it.
type Decision string

// The decisions.
const (
	DirectPlay Decision = "direct_play"
	Copy       Decision = "copy"
	Transcoded Decision = "transcode"
	BurnIn     Decision = "burn_in"
	External   Decision = "external"
	NoStream   Decision = "none"
)

// BitrateSource says where an estimated bitrate came from.
type BitrateSource string

// The sources of a bitrate.
const (
	FromTranscode BitrateSource = "transcode"
	FromSource    BitrateSource = "source"
)

// In a projection an empty string or a nil pointer is a datum Jellyfin did not
// report. There is no zero that stands for it.

// Projection is how a play is being streamed (L15).
type Projection struct {
	PlayMethod, MediaSourceID     string
	Container, DeliveredContainer string
	// Video, Audio and Subtitle are nil when no such stream was reported.
	Video, Audio, Subtitle *Selected
	TranscodeReasons       []string
	// ServerHWSetting is the server-wide acceleration setting while it
	// transcodes. It does not say this stream used it.
	ServerHWSetting string
	// Bitrate is an estimate: nothing measures the stream.
	Bitrate       *int64
	BitrateSource BitrateSource
}

// Selected is one selected stream: what the file has and what is delivered.
type Selected struct {
	// Source is nil when the selected stream is not listed.
	Source   *SourceStream
	Decision Decision
	// Derived says the decision was inferred.
	Derived bool
	// Delivered is empty where Jellyfin does not say what arrives.
	Delivered Delivered
}

// SourceStream is a track of the file.
type SourceStream struct {
	Index                                                                         int
	Codec, Profile, Language, Title, ChannelLayout, VideoRangeType, SpatialFormat string
	Level, FrameRate                                                              *float64
	Channels, Width, Height, BitDepth                                             *int
	Bitrate                                                                       *int64
	Default, Forced, External                                                     bool
}

// Delivered is what the client receives of a track.
type Delivered struct {
	Codec                   string
	Width, Height, Channels *int
	// VideoRangeType and SpatialFormat are known only for a direct stream.
	VideoRangeType, SpatialFormat string
}

// Segment is a stretch of a play streamed one way.
type Segment struct {
	Ordinal int
	From    time.Time
	Projection
}

// Gauges are values that change with every snapshot and make no new segment.
type Gauges struct {
	Position      time.Duration
	Bitrate       *int64
	BitrateSource BitrateSource
	// DerivedSpeed is encoding frames per second over the source's.
	DerivedSpeed, TranscodeProgress *float64
}

// LiveChannel is what a live TV play is watching.
type LiveChannel struct {
	Channel, Number string
	Program         *Program
}

// ChangeCause is what mainly brought a new segment about.
type ChangeCause string

// The causes.
const (
	CausePlayMethod  ChangeCause = "play_method"
	CauseAudio       ChangeCause = "audio_track"
	CauseSubtitle    ChangeCause = "subtitle_track"
	CauseMediaSource ChangeCause = "media_source"
	CauseTranscode   ChangeCause = "transcode"
	CauseRejoin      ChangeCause = "rejoin"
)

// FieldChange is one value before and after. Empty means not reported.
type FieldChange struct{ Field, Before, After string }

// StreamChange is the end of one segment and the start of the next, which is
// the play's Segment.
type StreamChange struct {
	At       time.Time
	Position time.Duration
	Cause    ChangeCause
	Fields   []FieldChange
	Previous Segment
	// DecisionChanged says the play method or a stream decision changed, which
	// is what on_change announces.
	DecisionChanged bool
}
