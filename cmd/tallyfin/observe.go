package main

import (
	"errors"
	"io"
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/vavallee/tallyfin/internal/redact"
	"github.com/vavallee/tallyfin/internal/version"
)

func newLogger(out io.Writer, level slog.Leveler, maskUsernames bool) *slog.Logger {
	if maskUsernames {
		return redact.NewLogger(out, level, redact.MaskUsernames())
	}
	return redact.NewLogger(out, level)
}

// newRegistry holds everything /metrics serves: the Go runtime, the process,
// the build, and what the parts of the service add.
func newRegistry(build version.Info) (*prometheus.Registry, error) {
	registry := prometheus.NewRegistry()
	info := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "tallyfin_build_info", Help: "1, labelled with the running build.",
		ConstLabels: prometheus.Labels{"version": build.Version, "commit": build.Commit},
	})
	info.Set(1)
	return registry, errors.Join(registry.Register(info), registry.Register(collectors.NewGoCollector()),
		registry.Register(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{})))
}
