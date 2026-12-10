package web

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/ingest"
)

// Users says how a Jellyfin user is shown: the friendly name given to it, if
// any, and whether it is archived.
type Users interface {
	Label(ctx context.Context, serverID int64, user string) (friendly string, archived bool, err error)
}

// Everything below is left out when Jellyfin did not report it; no zero stands
// for it. A pointer is a number for which zero is a value.

type sourceResponse struct {
	Codec          string   `json:"codec,omitempty"`
	Profile        string   `json:"profile,omitempty"`
	Language       string   `json:"language,omitempty"`
	Title          string   `json:"title,omitempty"`
	ChannelLayout  string   `json:"channelLayout,omitempty"`
	VideoRangeType string   `json:"videoRangeType,omitempty"`
	SpatialFormat  string   `json:"spatialFormat,omitempty"`
	Width          *int     `json:"width,omitempty"`
	Height         *int     `json:"height,omitempty"`
	Channels       *int     `json:"channels,omitempty"`
	BitDepth       *int     `json:"bitDepth,omitempty"`
	FrameRate      *float64 `json:"frameRate,omitempty"`
	BitsPerSecond  *int64   `json:"bitsPerSecond,omitempty"`
	External       bool     `json:"external,omitempty"`
	Forced         bool     `json:"forced,omitempty"`
}

type deliveredResponse struct {
	Codec          string `json:"codec,omitempty"`
	Width          *int   `json:"width,omitempty"`
	Height         *int   `json:"height,omitempty"`
	Channels       *int   `json:"channels,omitempty"`
	VideoRangeType string `json:"videoRangeType,omitempty"`
	SpatialFormat  string `json:"spatialFormat,omitempty"`
}

type trackResponse struct {
	Decision  string             `json:"decision,omitempty"`
	Derived   bool               `json:"derived,omitempty"`
	Source    *sourceResponse    `json:"source,omitempty"`
	Delivered *deliveredResponse `json:"delivered,omitempty"`
}

type streamResponse struct {
	PlayMethod        string         `json:"playMethod,omitempty"`
	Container         string         `json:"container,omitempty"`
	DeliveredFormat   string         `json:"deliveredContainer,omitempty"`
	Video             *trackResponse `json:"video,omitempty"`
	Audio             *trackResponse `json:"audio,omitempty"`
	Subtitle          *trackResponse `json:"subtitle,omitempty"`
	TranscodeReasons  []string       `json:"transcodeReasons,omitempty"`
	ServerHWSetting   string         `json:"serverHardwareSetting,omitempty"`
	BitsPerSecond     *int64         `json:"bitsPerSecond,omitempty"`
	BitrateSource     string         `json:"bitrateSource,omitempty"`
	BitrateIsEstimate bool           `json:"bitrateIsEstimate,omitempty"`
	TranscodeSpeed    *float64       `json:"transcodeSpeed,omitempty"`
	TranscodeProgress *float64       `json:"transcodeProgress,omitempty"`
}

type programResponse struct {
	Title string     `json:"title,omitempty"`
	Start *time.Time `json:"start,omitempty"`
	End   *time.Time `json:"end,omitempty"`
}

type channelResponse struct {
	Channel string           `json:"channel,omitempty"`
	Number  string           `json:"number,omitempty"`
	Program *programResponse `json:"program,omitempty"`
}

type activityResponse struct {
	ID              string           `json:"id"`
	ServerID        int64            `json:"serverId"`
	UserID          string           `json:"userId"`
	UserName        string           `json:"userName,omitempty"`
	UserArchived    bool             `json:"userArchived,omitempty"`
	ItemID          string           `json:"itemId"`
	Title           string           `json:"title,omitempty"`
	Snapshot        ingest.Title     `json:"snapshot"`
	Client          string           `json:"client,omitempty"`
	ClientVersion   string           `json:"clientVersion,omitempty"`
	DeviceName      string           `json:"deviceName,omitempty"`
	DeviceType      string           `json:"deviceType,omitempty"`
	Network         string           `json:"network,omitempty"`
	Address         string           `json:"address,omitempty"`
	State           string           `json:"state"`
	StartedAt       time.Time        `json:"startedAt"`
	PositionSeconds int64            `json:"positionSeconds"`
	RuntimeSeconds  int64            `json:"runtimeSeconds,omitempty"`
	Stream          streamResponse   `json:"stream"`
	LiveChannel     *channelResponse `json:"liveChannel,omitempty"`
	StopRequestedAt *time.Time       `json:"stopRequestedAt,omitempty"`
}

// activityBody is a play as shown to p. The viewer's address is for those who
// administer or watch over the server, not for the user role.
func (d Deps) activityBody(ctx context.Context, p authz.Principal, a ingest.Activity) activityResponse {
	at := a.Play
	out := activityResponse{
		ID: at.ID, ServerID: a.Server, UserID: at.UserID, UserName: a.Description.UserName, ItemID: at.ItemID,
		Title: a.Description.Title, Snapshot: a.Description.Snapshot, Client: a.Description.Client,
		ClientVersion: a.Description.ClientVersion, DeviceName: a.Description.DeviceName,
		DeviceType: a.Description.DeviceType, Network: string(at.Network),
		State: "playing", StartedAt: at.StartedAt, PositionSeconds: int64(at.Now.Position.Seconds()),
		RuntimeSeconds: int64(at.Runtime.Seconds()), Stream: streamBody(at), LiveChannel: channelBody(at.Live),
	}
	if p.Role != authz.User {
		out.Address = at.RemoteAddress
	}
	if at.Paused {
		out.State = "paused"
	}
	if !a.StopRequested.IsZero() {
		out.StopRequestedAt = &a.StopRequested
	}
	d.label(ctx, &out)
	return out
}

// label puts the friendly name and the archived mark on out. Failing to read
// them is not worth losing the play over.
func (d Deps) label(ctx context.Context, out *activityResponse) {
	if d.Users == nil {
		return
	}
	friendly, archived, err := d.Users.Label(ctx, out.ServerID, out.UserID)
	if err != nil {
		d.Logger.Warn("a user's name could not be read", "server", out.ServerID, "error", err)
		return
	}
	if friendly != "" {
		out.UserName = friendly
	}
	out.UserArchived = archived
}

func streamBody(p play.Instance) streamResponse {
	s := p.Segment
	return streamResponse{
		PlayMethod: s.PlayMethod, Container: s.Container, DeliveredFormat: s.DeliveredContainer,
		Video: trackBody(s.Video), Audio: trackBody(s.Audio), Subtitle: trackBody(s.Subtitle),
		TranscodeReasons: s.TranscodeReasons, ServerHWSetting: s.ServerHWSetting,
		BitsPerSecond: s.Bitrate, BitrateSource: string(s.BitrateSource), BitrateIsEstimate: s.Bitrate != nil,
		TranscodeSpeed: p.Now.DerivedSpeed, TranscodeProgress: p.Now.TranscodeProgress,
	}
}

func trackBody(s *play.Selected) *trackResponse {
	if s == nil {
		return nil
	}
	out := &trackResponse{Decision: string(s.Decision), Derived: s.Derived}
	if t := s.Source; t != nil {
		out.Source = &sourceResponse{
			Codec: t.Codec, Profile: t.Profile, Language: t.Language, Title: t.Title, ChannelLayout: t.ChannelLayout,
			VideoRangeType: t.VideoRangeType, SpatialFormat: t.SpatialFormat, Width: t.Width, Height: t.Height,
			Channels: t.Channels, BitDepth: t.BitDepth, FrameRate: t.FrameRate, BitsPerSecond: t.Bitrate,
			External: t.External, Forced: t.Forced,
		}
	}
	if to := s.Delivered; to != (play.Delivered{}) {
		out.Delivered = &deliveredResponse{Codec: to.Codec, Width: to.Width, Height: to.Height, Channels: to.Channels,
			VideoRangeType: to.VideoRangeType, SpatialFormat: to.SpatialFormat}
	}
	return out
}

func channelBody(c *play.LiveChannel) *channelResponse {
	if c == nil {
		return nil
	}
	out := &channelResponse{Channel: c.Channel, Number: c.Number}
	if p := c.Program; p != nil {
		out.Program = &programResponse{Title: p.Title, Start: knownTime(p.Start), End: knownTime(p.End)}
	}
	return out
}

func knownTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

type streamInfoResponse struct {
	Source     string          `json:"source"`
	ReceivedAt time.Time       `json:"receivedAt"`
	Session    json.RawMessage `json:"session"`
}

// streamInfo is the session document last seen of an open play, without what is
// never stored (docs/ARCHITECTURE.md 4.3).
func (d Deps) streamInfo(w http.ResponseWriter, r *http.Request) error {
	if d.Activity == nil {
		return errLiveUnavailable
	}
	id := r.PathValue("id")
	for _, a := range d.Activity.Activity() {
		if a.Play.ID == id && len(a.Last.Body) > 0 {
			return inbound.WriteJSON(w, http.StatusOK,
				streamInfoResponse{Source: a.Last.Source, ReceivedAt: a.Last.Received, Session: a.Last.Body})
		}
	}
	return errNoPlay
}
