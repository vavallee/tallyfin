package store

import (
	"encoding/json"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

// source is a track of the file, as stored: what Jellyfin did not report is
// left out.
type source struct {
	Index          int      `json:"index"`
	Codec          string   `json:"codec,omitempty"`
	Profile        string   `json:"profile,omitempty"`
	Language       string   `json:"language,omitempty"`
	Title          string   `json:"title,omitempty"`
	ChannelLayout  string   `json:"channelLayout,omitempty"`
	VideoRangeType string   `json:"rangeType,omitempty"`
	SpatialFormat  string   `json:"spatialFormat,omitempty"`
	Level          *float64 `json:"level,omitempty"`
	FrameRate      *float64 `json:"frameRate,omitempty"`
	Channels       *int     `json:"channels,omitempty"`
	Width          *int     `json:"width,omitempty"`
	Height         *int     `json:"height,omitempty"`
	BitDepth       *int     `json:"bitDepth,omitempty"`
	Bitrate        *int64   `json:"bitrate,omitempty"`
	Default        bool     `json:"default,omitempty"`
	Forced         bool     `json:"forced,omitempty"`
	External       bool     `json:"external,omitempty"`
}

// delivered is what the client receives, with how the segment as a whole is
// streamed, which the table has no column for.
type delivered struct {
	Codec              string `json:"codec,omitempty"`
	Width              *int   `json:"width,omitempty"`
	Height             *int   `json:"height,omitempty"`
	Channels           *int   `json:"channels,omitempty"`
	VideoRangeType     string `json:"rangeType,omitempty"`
	SpatialFormat      string `json:"spatialFormat,omitempty"`
	PlayMethod         string `json:"playMethod,omitempty"`
	Container          string `json:"container,omitempty"`
	DeliveredContainer string `json:"deliveredContainer,omitempty"`
	Bitrate            *int64 `json:"bitrate,omitempty"`
	BitrateSource      string `json:"bitrateSource,omitempty"`
}

func sourceOf(s *play.SourceStream) *source {
	if s == nil {
		return nil
	}
	return &source{
		Index: s.Index, Codec: s.Codec, Profile: s.Profile, Language: s.Language, Title: s.Title,
		ChannelLayout: s.ChannelLayout, VideoRangeType: s.VideoRangeType, SpatialFormat: s.SpatialFormat,
		Level: s.Level, FrameRate: s.FrameRate, Channels: s.Channels, Width: s.Width, Height: s.Height,
		BitDepth: s.BitDepth, Bitrate: s.Bitrate, Default: s.Default, Forced: s.Forced, External: s.External,
	}
}

// segment stores the selected streams of a play's segment.
func (w *writer) segment(playID string, s play.Segment) error {
	for kind, selected := range map[string]*play.Selected{"video": s.Video, "audio": s.Audio, "subtitle": s.Subtitle} {
		if selected == nil {
			continue
		}
		src, err := json.Marshal(sourceOf(selected.Source))
		if err != nil {
			return err
		}
		out, err := json.Marshal(delivered{
			Codec: selected.Delivered.Codec, Width: selected.Delivered.Width, Height: selected.Delivered.Height,
			Channels: selected.Delivered.Channels, VideoRangeType: selected.Delivered.VideoRangeType,
			SpatialFormat: selected.Delivered.SpatialFormat, PlayMethod: s.PlayMethod, Container: s.Container,
			DeliveredContainer: s.DeliveredContainer, Bitrate: s.Bitrate, BitrateSource: string(s.BitrateSource),
		})
		if err != nil {
			return err
		}
		derived, err := json.Marshal(map[string]bool{"decision": selected.Derived})
		if err != nil {
			return err
		}
		reasons := s.TranscodeReasons
		if reasons == nil {
			reasons = []string{}
		}
		if src == nil || string(src) == "null" {
			src = []byte("{}")
		}
		_, err = w.tx.Exec(w.ctx, `insert into play_stream (play_id, kind, segment, valid_from, source, decision, delivered,
				transcode_reasons, hardware, derived)
			select id, $2::text, $3::int, $4::timestamptz, $5::jsonb, nullif($6, ''), $7::jsonb, $8::text[], nullif($9, ''),
				$10::jsonb
			from play where id = $1`,
			playID, kind, s.Ordinal, s.From, string(src), string(selected.Decision), string(out), reasons,
			s.ServerHWSetting, string(derived))
		if err != nil {
			return err
		}
	}
	return nil
}
