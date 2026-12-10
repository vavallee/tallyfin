package web

import (
	"net/url"
	"slices"
	"testing"
)

// Whatever the query says, what reaches the store is from the closed sets.
func FuzzPlaysQuery(f *testing.F) {
	f.Add("sort=date&order=desc&mediaType=movie,episode&limit=25")
	f.Add("startDate=2026-01-01&timeZone=Europe/London&providerId=Tmdb:1")
	f.Fuzz(func(t *testing.T, raw string) {
		values, err := url.ParseQuery(raw)
		if err != nil {
			return
		}
		got, err := playsQuery(values)
		if err != nil {
			return
		}
		if !got.Sort.Valid() || got.Limit < 1 || got.Limit > maxPlays || got.Offset < 0 ||
			len(got.Search) > maxSearch || slices.Contains(got.IDs, "") {
			t.Errorf("%q: %+v", raw, got)
		}
	})
}
