package play

// Header is the summary above live activity (L16).
type Header struct {
	// Streams counts open plays; the three after it those of each play method.
	Streams, DirectPlay, DirectStream, Transcode int
	// The bandwidths are estimates in bits per second, nil when no stream they
	// would sum reports a bitrate.
	Bandwidth, LANBandwidth, WANBandwidth *int64
	// WithoutBitrate counts the streams left out of the bandwidths.
	WithoutBitrate int
}

// Summarise counts the open plays.
func Summarise(open []Instance) Header {
	return Header{}
}
