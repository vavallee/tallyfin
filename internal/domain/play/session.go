package play

import "time"

// Session is what one snapshot shows of one Jellyfin session.
type Session struct {
	ID, UserID, DeviceID string
	// AdditionalUserIDs are the others watching in this session.
	AdditionalUserIDs []string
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

// Item is what the rules read of a NowPlayingItem.
type Item struct {
	ID, Type, ExtraType string
	Runtime             time.Duration
}
