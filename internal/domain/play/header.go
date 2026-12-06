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
	h := Header{Streams: len(open)}
	for _, p := range open {
		h.countMethod(p.Segment.PlayMethod)
		h.addBitrate(p)
	}
	return h
}

func (h *Header) countMethod(method string) {
	switch method {
	case methodDirectPlay:
		h.DirectPlay++
	case methodDirectStream:
		h.DirectStream++
	case methodTranscode:
		h.Transcode++
	}
}

func (h *Header) addBitrate(p Instance) {
	rate := p.Now.Bitrate
	if rate == nil {
		h.WithoutBitrate++
		return
	}
	h.Bandwidth = sum(h.Bandwidth, *rate)
	switch p.Network {
	case LAN:
		h.LANBandwidth = sum(h.LANBandwidth, *rate)
	case WAN:
		h.WANBandwidth = sum(h.WANBandwidth, *rate)
	}
}

// sum adds to a total that may not have started.
func sum(total *int64, n int64) *int64 {
	if total != nil {
		n += *total
	}
	return &n
}
