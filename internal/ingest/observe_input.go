package ingest

import (
	"context"
	"encoding/json"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

// seen is one list of sessions as the rules and the store need it.
type seen struct {
	sessions []play.Session
	// documents are the cleaned documents of the sessions that are recorded,
	// by session id.
	documents    map[string]Document
	descriptions map[string]Description
	names        map[string]string
}

// read prepares sessions for the rules: it leaves out what must not be stored
// (L2, TM 8) and cleans the documents.
func (w *worker) read(ctx context.Context, sessions []jellyfin.Session, source string, now time.Time) seen {
	s := seen{
		documents: map[string]Document{}, descriptions: map[string]Description{}, names: map[string]string{},
	}
	excludedUsers := map[string]bool{}
	clean := make([]jellyfin.Session, len(sessions))
	for i, raw := range sessions {
		clean[i] = w.withoutNUL(raw)
		observed := Observe([]jellyfin.Session{clean[i]})[0]
		if clean[i].NowPlayingItem != nil {
			observed.Excluded = w.excluded(ctx, clean[i], &observed, excludedUsers)
		}
		s.sessions = append(s.sessions, observed)
	}
	// Every exclusion is known before any document is cleaned: a user excluded
	// by one session is also removed from the guests of another.
	for i, js := range clean {
		if js.NowPlayingItem == nil || s.sessions[i].Excluded {
			continue
		}
		s.names[js.UserID] = js.UserName
		for _, other := range js.AdditionalUsers {
			s.names[other.UserID] = other.UserName
		}
		s.descriptions[js.ID] = Describe(js)
		s.documents[js.ID] = w.document(js, source, now, excludedUsers)
	}
	return s
}

// withoutNUL decodes the session again when a string of it holds a NUL
// character, which PostgreSQL stores nowhere.
func (w *worker) withoutNUL(s jellyfin.Session) jellyfin.Session {
	raw, err := WithoutNUL(s.Raw)
	if err != nil || len(raw) == len(s.Raw) {
		return s
	}
	var clean jellyfin.Session
	if json.Unmarshal(raw, &clean) != nil {
		return s
	}
	clean.Raw = raw
	return clean
}

// known says whether a play of the session is open or held, so that a failure
// to ask whether it is excluded does not end it.
func (w *worker) known(s jellyfin.Session) bool {
	match := func(p play.Instance) bool {
		return p.SessionID == s.ID && p.UserID == s.UserID && p.ItemID == s.NowPlayingItem.ID
	}
	state := w.state
	for _, group := range [][]play.Instance{state.Open, state.Held} {
		for _, p := range group {
			if match(p) {
				return true
			}
		}
	}
	return false
}

// excluded decides whether a session is left out. Without an answer, a play
// that is already open goes on and no other is opened (M1.4).
func (w *worker) excluded(ctx context.Context, s jellyfin.Session, observed *play.Session, users map[string]bool) bool {
	if s.UserID == "" {
		return true
	}
	item := s.NowPlayingItem.ID
	excluded, err := w.cfg.Excluder.Excluded(ctx, w.id, s.UserID, item)
	if err != nil {
		w.cfg.Logger.Warn("exclusion is not known", "server", w.id, "error", err)
		excluded = !w.known(s)
	}
	if excluded {
		users[s.UserID] = true
	}
	observed.AdditionalUserIDs = observed.AdditionalUserIDs[:0:0]
	for _, other := range s.AdditionalUsers {
		if barred, err := w.cfg.Excluder.Excluded(ctx, w.id, other.UserID, item); err != nil || barred {
			users[other.UserID] = true
			continue
		}
		observed.AdditionalUserIDs = append(observed.AdditionalUserIDs, other.UserID)
	}
	return excluded
}

func (w *worker) document(s jellyfin.Session, source string, now time.Time, excluded map[string]bool) Document {
	body, err := Clean(s.Raw, Rules{KeepAddresses: w.cfg.KeepAddresses, ExcludedUsers: excluded})
	if err != nil {
		w.cfg.Logger.Warn("a session document is not stored", "server", w.id, "error", err)
		return Document{}
	}
	return Document{Source: source, SessionID: s.ID, Body: body, Received: now}
}

// Describe is what is stored once about a play.
func Describe(s jellyfin.Session) Description {
	item := s.NowPlayingItem
	return Description{
		UserName: s.UserName, Title: item.Name,
		Snapshot: Title{
			Type: item.Type, SeriesName: item.SeriesName, SeasonName: item.SeasonName, Index: item.IndexNumber,
			ParentIndex: item.ParentIndexNumber, ProductionYear: item.ProductionYear, Album: item.Album,
			AlbumArtist: item.AlbumArtist, Artists: item.Artists, ChannelName: item.ChannelName,
		},
		Client: s.Client, ClientVersion: s.ApplicationVersion, DeviceName: s.DeviceName, DeviceType: s.DeviceType,
	}
}
