package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/vavallee/tallyfin/internal/outbound"
)

const (
	// activeWithin is how far back Sessions looks: longer than the longest
	// pause between a client's check-ins that still counts (SCOPE.md 5).
	activeWithin = 960 * time.Second
	itemFields   = "DateCreated,MediaSources,OriginalTitle,Path,ProviderIds"
	// catalogueTypes are the items the catalogue holds. A query without a type
	// filter also returns folders, and a real server drops a row after paging,
	// so its pages come back short before the end.
	catalogueTypes = "Movie,Series,Season,Episode,MusicArtist,MusicAlbum,Audio,MusicVideo,Video,Book,AudioBook"

	defaultKeepAlive = 30 * time.Second
	// defaultSilence allows one keep-alive answer to go missing.
	defaultSilence = 75 * time.Second
)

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
func New(api API, upstream int64) *Client {
	return &Client{api: api, upstream: upstream, KeepAlive: defaultKeepAlive, Silence: defaultSilence}
}

type send func(context.Context, int64, outbound.Request) (*outbound.Response, error)

// fetch reads a JSON answer. A body decode refuses is recorded as Invalid, so a
// strange answer is a failure and never an empty result (C20).
func fetch[T any](ctx context.Context, c *Client, how send, req outbound.Request, decode func([]byte) (T, error)) (T, error) {
	var out T
	req.Parse = func(body []byte) (err error) {
		out, err = decode(body)
		return err
	}
	if _, err := how(ctx, c.upstream, req); err != nil {
		var none T
		return none, err
	}
	return out, nil
}

// object reads a JSON object that valid accepts.
func object[T any](valid func(T) bool) func([]byte) (T, error) {
	return func(body []byte) (T, error) {
		var out *T
		if err := json.Unmarshal(body, &out); err != nil || out == nil || !valid(*out) {
			var none T
			return none, errors.New("not the expected object")
		}
		return *out, nil
	}
}

// list reads a JSON array in which every element has an identifier.
func list[T any](id func(T) string) func([]byte) ([]T, error) {
	return func(body []byte) ([]T, error) {
		var out []T
		if err := json.Unmarshal(body, &out); err != nil || out == nil {
			return nil, errors.New("not the expected list")
		}
		if slices.ContainsFunc(out, func(one T) bool { return id(one) == "" }) {
			return nil, errors.New("an entry has no id")
		}
		return out, nil
	}
}

func anyOf[T any](T) bool { return true }

// get is a call the key must be accepted for: a 403 means the key is wrong.
func get(path string) outbound.Request {
	return outbound.Request{Path: path, CredentialMustReach: true}
}

// publicRequest is the one call whose non-JSON answer means the server is
// upgrading (ROADMAP.md V12).
func publicRequest() outbound.Request {
	return outbound.Request{Path: "/System/Info/Public", NonJSONMeansUpgrade: true}
}

func identified(info SystemInfo) bool { return info.ID != "" && info.Version != "" }

// publicInfo refuses the answer of a server that is still starting: its
// placeholder says the setup wizard is not done (ROADMAP.md V12). So does a
// server nobody has set up, which has no API key either.
func publicInfo(body []byte) (SystemInfo, error) {
	info, err := object(identified)(body)
	if err == nil && !info.StartupWizardCompleted {
		return SystemInfo{}, outbound.ErrStarting
	}
	return info, err
}

// PublicInfo needs no credential and tells an upgrading server from a broken one.
func (c *Client) PublicInfo(ctx context.Context) (SystemInfo, error) {
	return fetch(ctx, c, c.api.Do, publicRequest(), publicInfo)
}

// ErrUnsupportedVersion refuses a server older than the oldest supported line.
var ErrUnsupportedVersion = errors.New("unsupported server: Jellyfin 10.11 or newer is required")

func supported(version string) error {
	v, err := ParseVersion(version)
	if err != nil || !v.AtLeast(10, 11) {
		return ErrUnsupportedVersion
	}
	return nil
}

// TestConnection is PublicInfo then Info as probes, which holds and the breaker
// do not stop. The first says whether a supported server is there, the second
// whether the key is accepted. With ErrUnsupportedVersion the public details are
// returned too, and the key has not been sent to Info.
func (c *Client) TestConnection(ctx context.Context) (SystemInfo, error) {
	public, err := fetch(ctx, c, c.api.Probe, publicRequest(), publicInfo)
	if err != nil {
		return SystemInfo{}, err
	}
	if err := supported(public.Version); err != nil {
		return public, err
	}
	return fetch(ctx, c, c.api.Probe, get("/System/Info"), object(identified))
}

// Info is the server's details.
func (c *Client) Info(ctx context.Context) (SystemInfo, error) {
	return fetch(ctx, c, c.api.Do, get("/System/Info"), object(identified))
}

// Configuration is the server's thresholds.
func (c *Client) Configuration(ctx context.Context) (Configuration, error) {
	return fetch(ctx, c, c.api.Do, get("/System/Configuration"), decodeConfiguration)
}

// decodeConfiguration refuses a document without the thresholds, which would
// otherwise read as thresholds of zero.
func decodeConfiguration(body []byte) (Configuration, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields["MaxResumePct"] == nil {
		return Configuration{}, errors.New("not a server configuration")
	}
	return object(anyOf[Configuration])(body)
}

// Network is the server's local subnets.
func (c *Client) Network(ctx context.Context) (Network, error) {
	return fetch(ctx, c, c.api.Do, get("/System/Configuration/network"), object(anyOf[Network]))
}

// Sessions are those active lately.
func (c *Client) Sessions(ctx context.Context) ([]Session, error) {
	req := get("/Sessions")
	req.Query = url.Values{"activeWithinSeconds": {strconv.Itoa(int(activeWithin.Seconds()))}}
	return fetch(ctx, c, c.api.Do, req, DecodeSessions)
}

// Users are all users.
func (c *Client) Users(ctx context.Context) ([]User, error) {
	return fetch(ctx, c, c.api.Do, get("/Users"), list(func(u User) string { return u.ID }))
}

// Libraries are the virtual folders.
func (c *Client) Libraries(ctx context.Context) ([]Library, error) {
	return fetch(ctx, c, c.api.Do, get("/Library/VirtualFolders"), list(func(l Library) string { return l.ItemID }))
}

func itemID(i Item) string { return i.ID }

// ItemsQuery selects a page of the catalogue.
type ItemsQuery struct {
	Start, Limit int
	// SavedSince asks for items saved since; zero for all. 10.11 returns
	// everything to an API key whatever it says.
	SavedSince    time.Time
	NewestCreated bool // newest first, for recently added
	// OldestCreated puts what is added while a library is read after what has
	// been.
	OldestCreated bool
	Parent        string // a library's id; empty for all
}

func (q ItemsQuery) values() url.Values {
	v := url.Values{
		"recursive": {"true"}, "enableTotalRecordCount": {"false"}, "fields": {itemFields},
		"includeItemTypes": {catalogueTypes},
		"startIndex":       {strconv.Itoa(q.Start)},
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if !q.SavedSince.IsZero() {
		v.Set("minDateLastSaved", q.SavedSince.UTC().Format(time.RFC3339))
	}
	if q.NewestCreated || q.OldestCreated {
		v.Set("sortBy", "DateCreated")
		v.Set("sortOrder", "Ascending")
	}
	if q.NewestCreated {
		v.Set("sortOrder", "Descending")
	}
	if q.Parent != "" {
		v.Set("parentId", q.Parent)
	}
	return v
}

// Items is one page of the catalogue. The next page starts Limit further on,
// however many this one held, and an empty page is the end.
func (c *Client) Items(ctx context.Context, q ItemsQuery) ([]Item, error) {
	if q.Parent != "" && !identifier.MatchString(q.Parent) {
		return nil, errors.New("not a Jellyfin identifier")
	}
	req := get("/Items")
	req.Query = q.values()
	return fetch(ctx, c, c.api.Do, req, func(body []byte) ([]Item, error) {
		var page struct {
			Items json.RawMessage `json:"Items"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, errors.New("not a page of items")
		}
		return list(itemID)(page.Items)
	})
}

// identifier is a Jellyfin id: a GUID with or without dashes. Anything else
// stays out of paths.
var identifier = regexp.MustCompile(`^[0-9A-Fa-f]{32}$|^[0-9A-Fa-f]{8}(?:-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}$`)

func pathWith(format, id string) (string, error) {
	if !identifier.MatchString(id) {
		return "", errors.New("not a Jellyfin identifier")
	}
	return fmt.Sprintf(format, id), nil
}

// Ancestors are the folders above an item as the user sees them: among them the
// library, of type CollectionFolder, whose id Libraries gives. Without a user
// the server answers with folders on disk, which are not libraries. A local
// extra has none (ROADMAP.md V10).
func (c *Client) Ancestors(ctx context.Context, item, user string) ([]Item, error) {
	path, err := pathWith("/Items/%s/Ancestors", item)
	if err != nil {
		return nil, err
	}
	if !identifier.MatchString(user) {
		return nil, errors.New("not a Jellyfin identifier")
	}
	req := get(path)
	req.Query = url.Values{"userId": {user}}
	return fetch(ctx, c, c.api.Do, req, list(itemID))
}

var imageKinds = []string{"Primary", "Backdrop", "Thumb", "Logo", "Banner", "Art"}

// Image is an item's picture, or word that the held one is current.
type Image struct {
	NotModified  bool
	ContentType  string
	LastModified string // what to ask with next time
	Body         []byte
}

// Image fetches an item's picture. since is the LastModified of the one held,
// or "". Jellyfin sends no ETag for images.
func (c *Client) Image(ctx context.Context, item, kind, tag string, maxWidth int, since string) (Image, error) {
	path, err := pathWith("/Items/%s/Images/", item)
	if err != nil || !slices.Contains(imageKinds, kind) {
		return Image{}, errors.Join(err, errors.New("not an image of an item"))
	}
	req := get(path + kind)
	req.Query, req.Header = url.Values{}, http.Header{}
	if tag != "" {
		url.Values(req.Query).Set("tag", tag)
	}
	if maxWidth > 0 {
		url.Values(req.Query).Set("maxWidth", strconv.Itoa(maxWidth))
	}
	if since != "" {
		req.Header.Set("If-Modified-Since", since)
	}
	response, err := c.api.Do(ctx, c.upstream, req)
	if err != nil {
		return Image{}, err
	}
	return Image{
		NotModified:  response.Status == http.StatusNotModified,
		ContentType:  response.Header.Get("Content-Type"),
		LastModified: response.Header.Get("Last-Modified"),
		Body:         response.Body,
	}, nil
}

// command posts to a session. It is sent once: repeating one is not safe.
func (c *Client) command(ctx context.Context, format, session string, body []byte) error {
	path, err := pathWith(format, session)
	if err != nil {
		return err
	}
	req := outbound.Request{Method: http.MethodPost, Path: path, Body: body, CredentialMustReach: true}
	if body != nil {
		req.Header = http.Header{"Content-Type": {"application/json"}}
	}
	_, err = c.api.Do(ctx, c.upstream, req)
	return err
}

// Stop asks a session to stop. The client may ignore it.
func (c *Client) Stop(ctx context.Context, session string) error {
	return c.command(ctx, "/Sessions/%s/Playing/Stop", session, nil)
}

// Message shows text on a session's screen.
func (c *Client) Message(ctx context.Context, session, header, text string, shown time.Duration) error {
	body, err := json.Marshal(struct {
		Header    string `json:"Header"`
		Text      string `json:"Text"`
		TimeoutMs int64  `json:"TimeoutMs,omitempty"`
	}{header, text, shown.Milliseconds()})
	if err != nil {
		return err
	}
	return c.command(ctx, "/Sessions/%s/Message", session, body)
}

// Ping reads the public information as a probe: holds and the breaker do not
// stop it. Its outcome tells a server that is upgrading from one that refuses.
func (c *Client) Ping(ctx context.Context) error {
	_, err := fetch(ctx, c, c.api.Probe, publicRequest(), publicInfo)
	return err
}

// IsIdentifier reports whether text has the form of a Jellyfin id, so that it
// can be part of a path.
func IsIdentifier(text string) bool { return identifier.MatchString(text) }

// IsImageKind reports whether Image serves pictures of this kind.
func IsImageKind(kind string) bool { return slices.Contains(imageKinds, kind) }
