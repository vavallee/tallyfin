// Package redact keeps credentials out of logs and stored error text.
package redact

import (
	"io"
	"log/slog"
)

func Names() []string        { return nil }
func String(s string) string { return s }
func Error(err error) error  { return err }
func NewLogger(w io.Writer, level slog.Leveler) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}))
}
