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
			CheckIn: s.LastPlaybackCheckIn,
		}
		for _, other := range s.AdditionalUsers {
			out[i].AdditionalUserIDs = append(out[i].AdditionalUserIDs, other.UserID)
		}
		if item := s.NowPlayingItem; item != nil {
			out[i].Item = &play.Item{
				ID: item.ID, Type: item.Type, ExtraType: item.ExtraType,
				Runtime: duration(item.RunTimeTicks),
			}
		}
	}
	return out
}
