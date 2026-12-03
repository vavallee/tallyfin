package jellyfin

import (
	"encoding/json"
	"time"
)

// Enumerations are strings, so a value a newer server adds is kept as sent.
type (
	// PlayMethod is DirectPlay, DirectStream or Transcode.
	PlayMethod string
	// TranscodeReason says why a stream is transcoded.
	TranscodeReason string
	// HardwareAcceleration is the encoder in use, such as vaapi.
	HardwareAcceleration string
)

// TranscodeReasons is a list of reasons.
type TranscodeReasons []TranscodeReason

// Session is one entry of GET /Sessions (SessionInfoDto). Raw is the document
// as Jellyfin sent it, including what is not decoded here.
type Session struct {
	ID                    string        `json:"Id"`
	UserID                string        `json:"UserId"`
	UserName              string        `json:"UserName"`
	AdditionalUsers       []SessionUser `json:"AdditionalUsers"`
	Client                string        `json:"Client"`
	ApplicationVersion    string        `json:"ApplicationVersion"`
	DeviceID              string        `json:"DeviceId"`
	DeviceName            string        `json:"DeviceName"`
	DeviceType            string        `json:"DeviceType"`
	RemoteEndPoint        string        `json:"RemoteEndPoint"`
	LastActivityDate      time.Time     `json:"LastActivityDate"`
	LastPlaybackCheckIn   time.Time     `json:"LastPlaybackCheckIn"`
	LastPausedDate        *time.Time    `json:"LastPausedDate"`
	SupportsRemoteControl bool          `json:"SupportsRemoteControl"`
	PlaylistItemID        string        `json:"PlaylistItemId"`
	NowPlayingItem        *Item         `json:"NowPlayingItem"`
	PlayState             PlayState     `json:"PlayState"`
	TranscodingInfo       *Transcoding  `json:"TranscodingInfo"`

	Raw json.RawMessage `json:"-"`
}

// SessionUser is a further user watching in a session.
type SessionUser struct {
	UserID   string `json:"UserId"`
	UserName string `json:"UserName"`
}

// PlayState is where playback stands.
type PlayState struct {
	PositionTicks       int64      `json:"PositionTicks"`
	IsPaused            bool       `json:"IsPaused"`
	IsMuted             bool       `json:"IsMuted"`
	CanSeek             bool       `json:"CanSeek"`
	AudioStreamIndex    *int       `json:"AudioStreamIndex"`
	SubtitleStreamIndex *int       `json:"SubtitleStreamIndex"`
	MediaSourceID       string     `json:"MediaSourceId"`
	LiveStreamID        string     `json:"LiveStreamId"`
	PlayMethod          PlayMethod `json:"PlayMethod"`
}

// Transcoding is what the server is producing for a session.
type Transcoding struct {
	Container            string               `json:"Container"`
	VideoCodec           string               `json:"VideoCodec"`
	AudioCodec           string               `json:"AudioCodec"`
	IsVideoDirect        bool                 `json:"IsVideoDirect"`
	IsAudioDirect        bool                 `json:"IsAudioDirect"`
	Bitrate              int64                `json:"Bitrate"`
	Framerate            float64              `json:"Framerate"`
	CompletionPercentage float64              `json:"CompletionPercentage"`
	Width                int                  `json:"Width"`
	Height               int                  `json:"Height"`
	AudioChannels        int                  `json:"AudioChannels"`
	HardwareAcceleration HardwareAcceleration `json:"HardwareAccelerationType"`
	Reasons              TranscodeReasons     `json:"TranscodeReasons"`
}

// Item is the part of BaseItemDto Tallyfin reads.
type Item struct {
	ID                string            `json:"Id"`
	Name              string            `json:"Name"`
	OriginalTitle     string            `json:"OriginalTitle"`
	Type              string            `json:"Type"`
	ExtraType         string            `json:"ExtraType"`
	MediaType         string            `json:"MediaType"`
	Container         string            `json:"Container"`
	Path              string            `json:"Path"`
	RunTimeTicks      int64             `json:"RunTimeTicks"`
	ProductionYear    int               `json:"ProductionYear"`
	SeriesID          string            `json:"SeriesId"`
	SeriesName        string            `json:"SeriesName"`
	SeasonID          string            `json:"SeasonId"`
	SeasonName        string            `json:"SeasonName"`
	IndexNumber       *int              `json:"IndexNumber"`
	ParentIndexNumber *int              `json:"ParentIndexNumber"`
	AlbumID           string            `json:"AlbumId"`
	Album             string            `json:"Album"`
	AlbumArtist       string            `json:"AlbumArtist"`
	Artists           []string          `json:"Artists"`
	ChannelName       string            `json:"ChannelName"`
	CurrentProgram    *Item             `json:"CurrentProgram"`
	DateCreated       time.Time         `json:"DateCreated"`
	ProviderIDs       map[string]string `json:"ProviderIds"`
	ImageTags         map[string]string `json:"ImageTags"`
	MediaSources      []MediaSource     `json:"MediaSources"`
	MediaStreams      []MediaStream     `json:"MediaStreams"`
}

// MediaSource is one version of an item's file.
type MediaSource struct {
	ID           string        `json:"Id"`
	Container    string        `json:"Container"`
	Size         int64         `json:"Size"`
	Bitrate      int64         `json:"Bitrate"`
	MediaStreams []MediaStream `json:"MediaStreams"`
}

// MediaStream is a video, audio or subtitle track.
type MediaStream struct {
	Index              int     `json:"Index"`
	Type               string  `json:"Type"`
	Codec              string  `json:"Codec"`
	Profile            string  `json:"Profile"`
	Level              float64 `json:"Level"`
	Language           string  `json:"Language"`
	Title              string  `json:"Title"`
	DisplayTitle       string  `json:"DisplayTitle"`
	ChannelLayout      string  `json:"ChannelLayout"`
	Channels           int     `json:"Channels"`
	SampleRate         int     `json:"SampleRate"`
	BitRate            int64   `json:"BitRate"`
	BitDepth           int     `json:"BitDepth"`
	Width              int     `json:"Width"`
	Height             int     `json:"Height"`
	AverageFrameRate   float64 `json:"AverageFrameRate"`
	VideoRange         string  `json:"VideoRange"`
	VideoRangeType     string  `json:"VideoRangeType"`
	AudioSpatialFormat string  `json:"AudioSpatialFormat"`
	IsInterlaced       bool    `json:"IsInterlaced"`
	IsDefault          bool    `json:"IsDefault"`
	IsForced           bool    `json:"IsForced"`
	IsExternal         bool    `json:"IsExternal"`
	IsHearingImpaired  bool    `json:"IsHearingImpaired"`
}

// SystemInfo describes a server; the public form needs no credential.
type SystemInfo struct {
	ID                     string `json:"Id"`
	ServerName             string `json:"ServerName"`
	Version                string `json:"Version"`
	ProductName            string `json:"ProductName"`
	OperatingSystem        string `json:"OperatingSystem"`
	LocalAddress           string `json:"LocalAddress"`
	StartupWizardCompleted bool   `json:"StartupWizardCompleted"`
}

// Configuration holds the server's played thresholds.
type Configuration struct {
	MinResumePct             int `json:"MinResumePct"`
	MaxResumePct             int `json:"MaxResumePct"`
	MinResumeDurationSeconds int `json:"MinResumeDurationSeconds"`
	MinAudiobookResume       int `json:"MinAudiobookResume"`
	MaxAudiobookResume       int `json:"MaxAudiobookResume"`
}

// Network holds what the server calls local.
type Network struct {
	LocalNetworkSubnets []string `json:"LocalNetworkSubnets"`
	KnownProxies        []string `json:"KnownProxies"`
}

// User is a Jellyfin user.
type User struct {
	ID              string     `json:"Id"`
	Name            string     `json:"Name"`
	PrimaryImageTag string     `json:"PrimaryImageTag"`
	LastLoginDate   *time.Time `json:"LastLoginDate"`
	Policy          struct {
		IsAdministrator bool `json:"IsAdministrator"`
		IsDisabled      bool `json:"IsDisabled"`
	} `json:"Policy"`
}

// Library is a virtual folder.
type Library struct {
	ItemID         string   `json:"ItemId"`
	Name           string   `json:"Name"`
	CollectionType string   `json:"CollectionType"`
	Locations      []string `json:"Locations"`
}

// Version is a server version. Jellyfin 12 dropped the leading "10.".
type Version struct{ Major, Minor, Patch int }

// ParseVersion reads "10.11.11", "12.4.0" and the like.
func ParseVersion(string) (Version, error) { return Version{}, errTodo }

// AtLeast reports whether v is major.minor or newer.
func (v Version) AtLeast(int, int) bool { return false }

// DecodeSessions reads a list of sessions. Anything that is not one is an
// error, never an empty list.
func DecodeSessions([]byte) ([]Session, error) { return nil, errTodo }
