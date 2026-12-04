package fixture

// kind says what a field may hold, and so what replaces a recorded value.
type kind int

// The kinds. keep is for the server's own vocabulary: enums, codec and client
// names, and containers, whose own fields have rules. Numbers and booleans pass
// whatever the kind.
const (
	keep       kind = iota
	user            // a user name
	name            // other text that could identify
	id              // an opaque identifier
	address         // an IP address, with or without a port
	subnet          // a network, address or proxy name
	url             // a server's URL
	path            // a file path
	when            // a time
	version         // a version number
	credential      // a credential: only whether one was there is kept
)

// allowed is the allowlist: a field not named here is dropped, so what a new
// Jellyfin release adds stays out until someone reads it and adds it.
var allowed = map[string]kind{}

func allow(k kind, keys ...string) {
	for _, key := range keys {
		allowed[key] = k
	}
}

func init() {
	// Sessions and playback.
	allow(user, "UserName")
	allow(name, "DeviceName")
	allow(address, "RemoteEndPoint")
	allow(version, "ApplicationVersion", "Version")
	allow(when, "LastActivityDate", "LastPlaybackCheckIn", "LastPausedDate")
	allow(keep, "Client", "DeviceType", "IsActive", "SupportsRemoteControl", "SupportsMediaControl",
		"HasCustomDeviceName", "PlayableMediaTypes", "SupportedCommands", "AdditionalUsers", "NowPlayingItem",
		"NowViewingItem", "NowPlayingQueue", "NowPlayingQueueFullItems", "PlayState", "TranscodingInfo", "Capabilities")
	allow(keep, "PositionTicks", "CanSeek", "IsPaused", "IsMuted", "VolumeLevel", "AudioStreamIndex",
		"SubtitleStreamIndex", "PlayMethod", "RepeatMode", "PlaybackOrder")
	allow(keep, "AudioCodec", "VideoCodec", "IsVideoDirect", "IsAudioDirect", "AudioChannels", "CompletionPercentage",
		"Framerate", "HardwareAccelerationType", "TranscodeReasons")
	allow(id, "Id", "UserId", "ItemId", "ServerId", "SeriesId", "SeasonId", "AlbumId", "ParentId", "MediaSourceId",
		"DeviceId", "PlaylistItemId", "PrimaryImageItemId", "MessageId", "PlaySessionId", "LiveStreamId", "ChannelId",
		"PrimaryImageTag", "UserPrimaryImageTag", "BackdropImageTags", "Primary", "Backdrop", "Logo", "Thumb")

	// Items and media.
	allow(name, "Name", "OriginalTitle", "SeriesName", "SeasonName", "Album", "AlbumArtist", "Artists", "Overview",
		"Genres", "ChannelName", "Title", "DisplayTitle")
	allow(path, "Path", "Locations")
	allow(when, "DateCreated", "DateLastSaved", "PremiereDate", "StartDate", "EndDate", "LastPlayedDate")
	allow(keep, "RunTimeTicks", "ProductionYear", "IsFolder", "Type", "MediaType", "ExtraType", "LocationType",
		"Container", "MediaStreams", "MediaSources", "ImageTags", "UserData", "IndexNumber", "ParentIndexNumber",
		"CommunityRating", "ChannelNumber", "CollectionType", "CurrentProgram")
	allow(keep, "Codec", "Profile", "Level", "Language", "TimeBase", "IsInterlaced", "BitRate", "Bitrate", "BitDepth",
		"Height", "Width", "AverageFrameRate", "AspectRatio", "Index", "IsDefault", "IsForced", "IsExternal",
		"IsHearingImpaired", "ChannelLayout", "Channels", "SampleRate", "VideoRange", "VideoRangeType",
		"AudioSpatialFormat", "Size", "Protocol")
	allow(keep, "PlaybackPositionTicks", "PlayCount", "Played", "IsFavorite", "PlayedPercentage", "PlayedAfterStart")

	// Server, users, libraries, activity log and websocket envelope.
	allow(name, "ServerName")
	allow(url, "LocalAddress")
	allow(subnet, "LocalNetworkSubnets", "KnownProxies")
	allow(when, "LastLoginDate", "Date")
	allow(name, "ShortOverview")
	allow(keep, "ProductName", "OperatingSystem", "StartupWizardCompleted", "MinResumePct", "MaxResumePct",
		"MinResumeDurationSeconds", "MinAudiobookResume", "MaxAudiobookResume", "Items", "TotalRecordCount",
		"StartIndex", "LibraryOptions", "EnablePhotos", "PreferredMetadataLanguage", "HasPassword",
		"HasConfiguredPassword", "Configuration", "AudioLanguagePreference", "SubtitleLanguagePreference",
		"SubtitleMode", "PlayDefaultAudioTrack", "Policy", "IsAdministrator", "IsDisabled", "Severity",
		"MessageType", "Data", "NotJSON")

	// A recorded timeline of a client (ROADMAP.md V2, V7, V9).
	allow(keep, "At", "Action", "Sessions", "Reports", "Route", "EventName", "ChannelType")

	// A device list, to see whether it carries credentials.
	allow(credential, "AccessToken")

	// The answer of a server that is still starting spells its names in lower
	// case (ROADMAP.md V12).
	allow(url, "localAddress")
	allow(name, "serverName")
	allow(version, "version")
	allow(id, "id")
	allow(keep, "productName", "operatingSystem", "startupWizardCompleted")
}
