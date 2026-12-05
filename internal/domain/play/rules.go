package play

// classes are the BaseItemKind values that are recorded (L2).
var classes = map[string]Class{
	"Movie":         Movie,
	"Episode":       Episode,
	"Audio":         Track,
	"MusicVideo":    MusicVideo,
	"Video":         OtherVideo,
	"Recording":     OtherVideo,
	"AudioBook":     Audiobook,
	"TvChannel":     LiveTV,
	"LiveTvProgram": LiveTV,
}

// records is rule L2.
func (st Settings) records(s Session) bool {
	if s.Excluded || s.Item == nil || (st.OwnDeviceID != "" && s.DeviceID == st.OwnDeviceID) {
		return false
	}
	_, recordable := classes[s.Item.Type]
	return recordable && s.Item.ID != "" && s.Item.ExtraType == ""
}
