package images_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/images"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
)

const item = "0123456789abcdef0123456789abcdef"

type directory struct{ err error }

func (d directory) Get(_ context.Context, id int64) (servers.Server, error) {
	return servers.Server{ID: id, UpstreamID: 7}, d.err
}

// api answers the one call a picture takes.
type api struct {
	jellyfin.API
	err      error
	upstream int64
	request  outbound.Request
}

func (a *api) Do(_ context.Context, upstreamID int64, req outbound.Request) (*outbound.Response, error) {
	a.upstream, a.request = upstreamID, req
	if a.err != nil {
		return nil, a.err
	}
	return &outbound.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"image/png"}}, Body: []byte(png)}, nil
}

func TestJellyfin_AsksTheServersUpstreamByIdentifiers(t *testing.T) {
	a := &api{}

	got, err := images.Jellyfin(directory{}, a).Image(t.Context(), 1, item, "Primary", "t1", 300, "")

	if err != nil || string(got.Body) != png || a.upstream != 7 || a.request.Path != "/Items/"+item+"/Images/Primary" {
		t.Errorf("%v, upstream %d, path %q", err, a.upstream, a.request.Path)
	}
}

func TestJellyfin_SaysWhyThereIsNoPicture(t *testing.T) {
	database := errors.New("database is down")
	for name, c := range map[string]struct {
		directory error
		api       error
		want      error
	}{
		"no such server":  {directory: servers.ErrNotFound, want: images.ErrNotFound},
		"no such picture": {api: &outbound.Error{Outcome: upstream.NotFound}, want: images.ErrNotFound},
		"unreachable":     {api: &outbound.Error{Outcome: upstream.Unavailable}, want: images.ErrUnavailable},
		"database":        {directory: database, want: database},
	} {
		_, err := images.Jellyfin(directory{c.directory}, &api{err: c.api}).Image(t.Context(), 1, item, "Primary", "", 300, "")
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
