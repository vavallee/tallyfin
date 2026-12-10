package jellyfin

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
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
	AlbumArtists      []Reference       `json:"AlbumArtists"`
	Artists           []string          `json:"Artists"`
	ChannelName       string            `json:"ChannelName"`
	ChannelNumber     string            `json:"ChannelNumber"`
	StartDate         *time.Time        `json:"StartDate"`
	EndDate           *time.Time        `json:"EndDate"`
	CurrentProgram    *Item             `json:"CurrentProgram"`
	DateCreated       time.Time         `json:"DateCreated"`
	ProviderIDs       map[string]string `json:"ProviderIds"`
	ImageTags         map[string]string `json:"ImageTags"`
	MediaSources      []MediaSource     `json:"MediaSources"`
	MediaStreams      []MediaStream     `json:"MediaStreams"`
}

// Reference names another item.
type Reference struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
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

// UnmarshalJSON reads a list, or the same names in one comma-separated string,
// as .NET writes a set of flags.
func (r *TranscodeReasons) UnmarshalJSON(data []byte) error {
	var joined string
	if json.Unmarshal(data, &joined) != nil {
		var list []TranscodeReason
		err := json.Unmarshal(data, &list)
		*r = list
		return err
	}
	*r = nil
	for _, reason := range strings.Split(joined, ",") {
		if reason = strings.TrimSpace(reason); reason != "" {
			*r = append(*r, TranscodeReason(reason))
		}
	}
	return nil
}

// accelerations are Jellyfin's HardwareAccelerationType members.
var accelerations = []HardwareAcceleration{"none", "amf", "qsv", "nvenc", "v4l2m2m", "vaapi", "videotoolbox", "rkmpp"}

// UnmarshalJSON gives a known member Jellyfin's casing whatever casing it came
// in, and keeps an unknown value as sent.
func (h *HardwareAcceleration) UnmarshalJSON(data []byte) error {
	var sent string
	if err := json.Unmarshal(data, &sent); err != nil {
		return err
	}
	*h = HardwareAcceleration(sent)
	for _, known := range accelerations {
		if strings.EqualFold(sent, string(known)) {
			*h = known
		}
	}
	return nil
}

var versionPattern = regexp.MustCompile(`^(\d{1,4})\.(\d{1,4})(?:\.(\d{1,6}))?(?:\.\d+)?(?:-[0-9A-Za-z.-]+)?$`)

// ParseVersion reads "10.11.11", "12.4.0" and the like.
func ParseVersion(s string) (Version, error) {
	parts := versionPattern.FindStringSubmatch(s)
	if parts == nil {
		return Version{}, errors.New("not a version number")
	}
	number := func(digits string) int {
		n, _ := strconv.Atoi(digits) // the pattern allows only a few digits
		return n
	}
	return Version{number(parts[1]), number(parts[2]), number(parts[3])}, nil
}

// AtLeast reports whether v is major.minor or newer.
func (v Version) AtLeast(major, minor int) bool {
	return v.Major > major || v.Major == major && v.Minor >= minor
}

// DecodeSessions reads a list of sessions. Anything that is not one is an
// error, never an empty list.
func DecodeSessions(data []byte) ([]Session, error) {
	var documents []json.RawMessage
	if err := json.Unmarshal(data, &documents); err != nil || documents == nil {
		return nil, errors.New("not a list of sessions")
	}
	sessions := make([]Session, len(documents))
	for i, document := range documents {
		if err := json.Unmarshal(document, &sessions[i]); err != nil {
			return nil, fmt.Errorf("session %d: %w", i, err)
		}
		if sessions[i].ID == "" {
			return nil, fmt.Errorf("session %d has no id", i)
		}
		sessions[i].Raw = document
	}
	return sessions, nil
}
