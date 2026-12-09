package images

import (
	"context"
	"errors"
	"fmt"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/outbound"
	"github.com/vavallee/tallyfin/internal/servers"
)

// Servers finds the server a picture is asked of.
type Servers interface {
	Get(ctx context.Context, id int64) (servers.Server, error)
}

type jellyfinSource struct {
	servers Servers
	api     jellyfin.API
}

// Jellyfin fetches pictures from the configured servers through the API
// manager.
func Jellyfin(s Servers, api jellyfin.API) Source { return jellyfinSource{s, api} }

func (j jellyfinSource) Image(ctx context.Context, server int64, item, kind, tag string, width int, since string) (jellyfin.Image, error) {
	found, err := j.servers.Get(ctx, server)
	if errors.Is(err, servers.ErrNotFound) {
		return jellyfin.Image{}, ErrNotFound
	}
	if err != nil {
		return jellyfin.Image{}, err
	}
	got, err := jellyfin.New(j.api, found.UpstreamID).Image(ctx, item, kind, tag, width, since)
	switch outbound.OutcomeOf(err) {
	case "":
		return got, err
	case upstream.NotFound:
		return jellyfin.Image{}, ErrNotFound
	}
	return jellyfin.Image{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
}
