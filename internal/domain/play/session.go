package play

import "time"

// Session is what one snapshot shows of one Jellyfin session.
type Session struct {
	ID, UserID, DeviceID string
	// AdditionalUserIDs are the others watching in this session.
	AdditionalUserIDs []string
	// RemoteAddress is the viewer's address as the server sees it.
	RemoteAddress string
	// PlayMethod and the selection are what the client last reported. A nil
	// index was not reported; a negative subtitle index is none.
	PlayMethod                string
	MediaSourceID             string
	AudioIndex, SubtitleIndex *int
	// Transcode is the server's transcoding job, if it reports one.
	Transcode *Transcode
	// Item is what the session is playing; nil when nothing is.
	Item     *Item
	Position time.Duration
	Paused   bool
	// CheckIn is Jellyfin's LastPlaybackCheckIn. Only whether it changed is
	// used: its clock is the server's, not Tallyfin's.
	CheckIn time.Time
	// Excluded says the user or the library is not to be recorded.
	Excluded bool
}

// Item is what the rules read of a NowPlayingItem. Zero values were not
// reported.
type Item struct {
	ID, Type, ExtraType string
	Runtime             time.Duration
	Container           string
	Streams             []Stream
	// SourceBitrates are the bitrates of the item's versions, by media source id.
	SourceBitrates map[string]int64
	// A live channel's name, number and current programme.
	Name, ChannelNumber string
	Program             *Program
}

// Stream is one track of a file, as Jellyfin lists it.
type Stream struct {
	Index                                                                         int
	Kind                                                                          string // Video, Audio or Subtitle
	Codec, Profile, Language, Title, ChannelLayout, VideoRangeType, SpatialFormat string
	Level, FrameRate                                                              float64
	Channels, Width, Height, BitDepth                                             int
	Bitrate                                                                       int64
	Default, Forced, External                                                     bool
}

// Transcode is Jellyfin's TranscodingInfo. Zero values were not reported.
type Transcode struct {
	Container, VideoCodec, AudioCodec string
	VideoDirect, AudioDirect          bool
	Bitrate                           int64
	Width, Height, AudioChannels      int
	Framerate, CompletionPercentage   float64
	HardwareAcceleration              string
	Reasons                           []string
}

// Program is what a live channel is showing.
type Program struct {
	ID, Title  string
	Start, End time.Time
}
