package ingest

import (
	"math"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

// tick is Jellyfin's unit of time.
const tick = 100 * time.Nanosecond

// duration is a count of ticks, bounded to what a time.Duration holds: a server
// can send any number.
func duration(ticks int64) time.Duration {
	return time.Duration(min(max(ticks, 0), math.MaxInt64/int64(tick))) * tick
}

// Observe is what the play rules read of a server's sessions. The caller marks
// the excluded ones.
func Observe(sessions []jellyfin.Session) []play.Session {
	out := make([]play.Session, len(sessions))
	for i, s := range sessions {
		out[i] = play.Session{
			ID: s.ID, UserID: s.UserID, DeviceID: s.DeviceID,
			Position: duration(s.PlayState.PositionTicks), Paused: s.PlayState.IsPaused,
			CheckIn:       s.LastPlaybackCheckIn,
			RemoteAddress: s.RemoteEndPoint,
			PlayMethod:    string(s.PlayState.PlayMethod), MediaSourceID: s.PlayState.MediaSourceID,
			AudioIndex: s.PlayState.AudioStreamIndex, SubtitleIndex: s.PlayState.SubtitleStreamIndex,
			Transcode: transcode(s.TranscodingInfo),
		}
		for _, other := range s.AdditionalUsers {
			out[i].AdditionalUserIDs = append(out[i].AdditionalUserIDs, other.UserID)
		}
		if s.NowPlayingItem != nil {
			out[i].Item = observeItem(*s.NowPlayingItem)
		}
	}
	return out
}

func observeItem(item jellyfin.Item) *play.Item {
	out := &play.Item{
		ID: item.ID, Type: item.Type, ExtraType: item.ExtraType, Runtime: duration(item.RunTimeTicks),
		Container: item.Container, Name: item.Name, ChannelNumber: item.ChannelNumber,
		Program: program(item.CurrentProgram),
	}
	for _, version := range item.MediaSources {
		if version.Bitrate > 0 {
			if out.SourceBitrates == nil {
				out.SourceBitrates = map[string]int64{}
			}
			out.SourceBitrates[version.ID] = version.Bitrate
		}
	}
	for _, m := range item.MediaStreams {
		out.Streams = append(out.Streams, play.Stream{
			Index: m.Index, Kind: m.Type, Codec: m.Codec, Profile: m.Profile, Language: m.Language, Title: m.Title,
			ChannelLayout: m.ChannelLayout, VideoRangeType: m.VideoRangeType, SpatialFormat: m.AudioSpatialFormat,
			Level: m.Level, FrameRate: m.AverageFrameRate, Channels: m.Channels, Width: m.Width, Height: m.Height,
			BitDepth: m.BitDepth, Bitrate: m.BitRate, Default: m.IsDefault, Forced: m.IsForced, External: m.IsExternal,
		})
	}
	return out
}

func program(p *jellyfin.Item) *play.Program {
	if p == nil {
		return nil
	}
	out := &play.Program{ID: p.ID, Title: p.Name}
	if p.StartDate != nil {
		out.Start = *p.StartDate
	}
	if p.EndDate != nil {
		out.End = *p.EndDate
	}
	return out
}

func transcode(t *jellyfin.Transcoding) *play.Transcode {
	if t == nil {
		return nil
	}
	out := &play.Transcode{
		Container: t.Container, VideoCodec: t.VideoCodec, AudioCodec: t.AudioCodec,
		VideoDirect: t.IsVideoDirect, AudioDirect: t.IsAudioDirect, Bitrate: t.Bitrate,
		Width: t.Width, Height: t.Height, AudioChannels: t.AudioChannels,
		Framerate: t.Framerate, CompletionPercentage: t.CompletionPercentage,
		HardwareAcceleration: string(t.HardwareAcceleration),
	}
	for _, reason := range t.Reasons {
		out.Reasons = append(out.Reasons, string(reason))
	}
	return out
}
