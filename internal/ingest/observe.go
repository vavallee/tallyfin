package ingest

import (
	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

// Observe is what the play rules read of a server's sessions.
func Observe(sessions []jellyfin.Session) []play.Session {
	return nil
}
