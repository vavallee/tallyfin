package web

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/vavallee/tallyfin/internal/inbound"
)

// metrics serves the registry in the Prometheus text format.
func metrics(gatherer prometheus.Gatherer) inbound.Handler {
	if gatherer == nil {
		gatherer = prometheus.NewRegistry()
	}
	handler := promhttp.HandlerFor(gatherer, promhttp.HandlerOpts{})
	return func(w http.ResponseWriter, r *http.Request) error {
		handler.ServeHTTP(w, r)
		return nil
	}
}

type logSettings struct {
	Level string `json:"level"`
}

var logLevels = map[string]slog.Level{
	"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
}

func (d Deps) writeLogSettings(w http.ResponseWriter) error {
	return inbound.WriteJSON(w, http.StatusOK, logSettings{strings.ToLower(d.LogLevel.Level().String())})
}

func (d Deps) getLogSettings(w http.ResponseWriter, _ *http.Request) error {
	return d.writeLogSettings(w)
}

// setLogSettings changes the level until the next start, which returns to the
// configured one.
func (d Deps) setLogSettings(w http.ResponseWriter, r *http.Request) error {
	var in logSettings
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	level, known := logLevels[in.Level]
	if !known {
		return &inbound.Problem{
			Status: http.StatusBadRequest, Code: "validation_failed", Detail: "level is debug, info, warn or error.",
		}
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: "log level " + in.Level})
	d.LogLevel.Set(level)
	return d.writeLogSettings(w)
}
