package jellyfin

import (
	"context"
	"errors"
	"time"

	"github.com/vavallee/tallyfin/internal/outbound"
)

var errTodo = errors.New("not implemented")

// API is the part of outbound.Manager the client uses: the only way it reaches
// a server.
type API interface {
	Do(ctx context.Context, id int64, req outbound.Request) (*outbound.Response, error)
	Probe(ctx context.Context, id int64, req outbound.Request) (*outbound.Response, error)
	Dial(ctx context.Context, id int64, req outbound.Request) (*outbound.Socket, error)
}

// Client talks to one Jellyfin server, named by its upstream id.
type Client struct {
	api      API
	upstream int64
	// KeepAlive is how often a subscription says it is there, and Silence how
	// long it waits for the server before giving the connection up.
	KeepAlive, Silence time.Duration
}

// New returns a client for the upstream.
func New(api API, upstream int64) *Client { return &Client{api: api, upstream: upstream} }

// ItemsQuery selects a page of the catalogue.
type ItemsQuery struct {
	Start, Limit  int
	SavedSince    time.Time // only items saved since; zero for all
	NewestCreated bool      // newest first, for recently added
}

// Image is an item's picture, or word that the held one is current.
type Image struct {
	NotModified bool
	ContentType string
	ETag        string
	Body        []byte
}

// PublicInfo needs no credential and tells an upgrading server from a broken one.
func (c *Client) PublicInfo(context.Context) (SystemInfo, error) { return SystemInfo{}, errTodo }

// TestConnection is PublicInfo then Info as a probe, which holds and the
// breaker do not stop.
func (c *Client) TestConnection(context.Context) (SystemInfo, error) { return SystemInfo{}, errTodo }

// Info is the server's details.
func (c *Client) Info(context.Context) (SystemInfo, error) { return SystemInfo{}, errTodo }

// Configuration is the server's thresholds.
func (c *Client) Configuration(context.Context) (Configuration, error) {
	return Configuration{}, errTodo
}

// Network is the server's local subnets.
func (c *Client) Network(context.Context) (Network, error) { return Network{}, errTodo }

// Sessions are those active lately.
func (c *Client) Sessions(context.Context) ([]Session, error) { return nil, errTodo }

// Users are all users.
func (c *Client) Users(context.Context) ([]User, error) { return nil, errTodo }

// Libraries are the virtual folders.
func (c *Client) Libraries(context.Context) ([]Library, error) { return nil, errTodo }

// Items is one page of the catalogue.
func (c *Client) Items(context.Context, ItemsQuery) ([]Item, error) { return nil, errTodo }

// Ancestors are the folders above an item.
func (c *Client) Ancestors(context.Context, string) ([]Item, error) { return nil, errTodo }

// Image fetches an item's picture. etag is the one held, or "".
func (c *Client) Image(_ context.Context, item, kind, tag string, maxWidth int, etag string) (Image, error) {
	return Image{}, errTodo
}

// Stop asks a session to stop. The client may ignore it.
func (c *Client) Stop(context.Context, string) error { return errTodo }

// Message shows text on a session's screen.
func (c *Client) Message(_ context.Context, session, header, text string, shown time.Duration) error {
	return errTodo
}
