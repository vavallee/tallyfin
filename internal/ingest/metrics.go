package ingest

import (
	"strconv"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vavallee/tallyfin/internal/domain/play"
)

var (
	connectionDesc = prometheus.NewDesc("tallyfin_ingest_connection",
		"1 for the state of a server's connection, which this process holds.", []string{"server", "status"}, nil)
	streamsDesc = prometheus.NewDesc("tallyfin_streams",
		"Open plays, by how they are streamed.", []string{"server", "play_method"}, nil)
	unreportedDesc = prometheus.NewDesc("tallyfin_streams_without_bitrate",
		"Open plays that report no bitrate and are left out of the bandwidth.", []string{"server"}, nil)
	bandwidthDesc = prometheus.NewDesc("tallyfin_stream_bandwidth_bits_per_second",
		"Estimated bandwidth of open plays; nothing measures it.", []string{"server", "network"}, nil)
)

// Describe implements prometheus.Collector.
func (s *Service) Describe(ch chan<- *prometheus.Desc) {
	ch <- connectionDesc
	ch <- streamsDesc
	ch <- unreportedDesc
	ch <- bandwidthDesc
}

// Collect implements prometheus.Collector, from the servers this process holds.
func (s *Service) Collect(ch chan<- prometheus.Metric) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, v := range s.views {
		server := strconv.FormatInt(id, 10)
		gauge := func(d *prometheus.Desc, value float64, labels ...string) {
			ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, value, append([]string{server}, labels...)...)
		}
		gauge(connectionDesc, 1, string(v.status))
		gauge(streamsDesc, float64(v.header.DirectPlay), "DirectPlay")
		gauge(streamsDesc, float64(v.header.DirectStream), "DirectStream")
		gauge(streamsDesc, float64(v.header.Transcode), "Transcode")
		gauge(unreportedDesc, float64(v.header.WithoutBitrate))
		bandwidth(v.header, gauge)
	}
}

// bandwidth reports each network's share; what is on neither is the rest.
func bandwidth(h play.Header, gauge func(*prometheus.Desc, float64, ...string)) {
	if h.Bandwidth == nil {
		return
	}
	var lan, wan int64
	if h.LANBandwidth != nil {
		lan = *h.LANBandwidth
	}
	if h.WANBandwidth != nil {
		wan = *h.WANBandwidth
	}
	gauge(bandwidthDesc, float64(lan), "lan")
	gauge(bandwidthDesc, float64(wan), "wan")
	gauge(bandwidthDesc, float64(*h.Bandwidth-lan-wan), "unknown")
}
