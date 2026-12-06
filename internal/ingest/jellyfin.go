package ingest

import (
	"context"
	"time"

	"github.com/vavallee/tallyfin/internal/jellyfin"
)

type jellyfinConnection struct{ client *jellyfin.Client }

// Jellyfin is a connection through the client of a server.
func Jellyfin(client *jellyfin.Client) Connection { return jellyfinConnection{client} }

func (c jellyfinConnection) Ping(ctx context.Context) error { return c.client.Ping(ctx) }

func (c jellyfinConnection) Sessions(ctx context.Context) ([]jellyfin.Session, error) {
	return c.client.Sessions(ctx)
}

func (c jellyfinConnection) Subscribe(ctx context.Context, interval time.Duration) (Stream, error) {
	subscription, err := c.client.Subscribe(ctx, interval)
	if err != nil {
		return nil, err
	}
	return subscription, nil
}

func (c jellyfinConnection) Stop(ctx context.Context, session string) error {
	return c.client.Stop(ctx, session)
}

func (c jellyfinConnection) Message(ctx context.Context, session, header, text string, shown time.Duration) error {
	return c.client.Message(ctx, session, header, text, shown)
}
