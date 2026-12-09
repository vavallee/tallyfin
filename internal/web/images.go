package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/images"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/jellyfin"
)

const (
	// How long a browser may keep a picture: a day when it was named with a
	// tag, which changes with the picture, and five minutes otherwise.
	keepTagged   = "private, max-age=86400"
	keepUntagged = "private, max-age=300"

	maxTag   = 64
	maxAsked = 100_000 // widths above are not a size anyone has
)

// Images is the artwork cache.
type Images interface {
	Get(ctx context.Context, ref images.Ref) (images.Picture, error)
	Clear(ctx context.Context) (int, error)
}

func (d Deps) imageRoutes() []inbound.Route {
	return []inbound.Route{
		{Method: http.MethodGet, Path: "/api/v1/images/{server}/{item}/{type}", Handle: d.image,
			Roles: []authz.Role{authz.Viewer, authz.User}, Scope: "catalogue:read", Data: authz.OwnData},
		{Method: http.MethodPost, Path: "/api/v1/maintenance/clear-cache", Handle: d.clearCache, BodyCap: 256,
			Scope: "settings:write", Data: authz.NoData, Audit: "cache.cleared"},
	}
}

var (
	errImagesUnavailable = &inbound.Problem{Status: http.StatusServiceUnavailable, Code: "images_unavailable"}
	errNoImage           = &inbound.Problem{Status: http.StatusNotFound, Code: "image_not_found", Detail: "There is no such picture."}
)

// imageRef reads which picture is asked for: identifiers and known words, and
// nothing that could be an address.
func imageRef(r *http.Request) (images.Ref, error) {
	invalid := &inbound.Problem{Status: http.StatusBadRequest, Code: "invalid_request", Detail: "That does not name a picture."}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return images.Ref{}, invalid
	}
	for name, values := range query {
		if name != "tag" && name != "maxWidth" || len(values) != 1 {
			return images.Ref{}, invalid
		}
	}
	server, err := strconv.ParseInt(r.PathValue("server"), 10, 64)
	ref := images.Ref{Server: server, Item: r.PathValue("item"), Kind: r.PathValue("type"), Tag: query.Get("tag")}
	if err != nil || server < 1 || !jellyfin.IsIdentifier(ref.Item) || !jellyfin.IsImageKind(ref.Kind) || !isTag(ref.Tag) {
		return images.Ref{}, invalid
	}
	asked := 0
	if query.Has("maxWidth") {
		if asked, err = strconv.Atoi(query.Get("maxWidth")); err != nil || asked < 1 || asked > maxAsked {
			return images.Ref{}, invalid
		}
	}
	ref.Width = images.Width(asked)
	return ref, nil
}

// isTag accepts an image tag, which is letters and digits, or none.
func isTag(tag string) bool {
	return len(tag) <= maxTag && !strings.ContainsFunc(tag, func(c rune) bool {
		return (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z')
	})
}

// maySee applies the data scope. Until the catalogue and the library rules of
// the user role exist (ROADMAP.md M3.5), a user sees the art of the items one
// of their linked users has played. Anything else is answered as not there.
func (d Deps) maySee(ctx context.Context, p authz.Principal, ref images.Ref) (bool, error) {
	if p.Role != authz.User {
		return true, nil
	}
	if d.Links == nil {
		return false, nil
	}
	return d.Links.Played(ctx, p.AccountID, ref.Server, ref.Item)
}

func (d Deps) image(w http.ResponseWriter, r *http.Request) error {
	if d.Images == nil {
		return errImagesUnavailable
	}
	ref, err := imageRef(r)
	if err != nil {
		return err
	}
	allowed, err := d.maySee(r.Context(), inbound.PrincipalFrom(r.Context()), ref)
	if err != nil {
		return err
	}
	if !allowed {
		return errNoImage
	}
	picture, err := d.Images.Get(r.Context(), ref)
	switch {
	case errors.Is(err, images.ErrNotFound):
		return errNoImage
	case errors.Is(err, images.ErrUnavailable), errors.Is(err, images.ErrNotImage):
		d.Logger.Warn("a picture could not be fetched", "server", ref.Server, "error", err)
		return &inbound.Problem{Status: http.StatusBadGateway, Code: "upstream_unreachable",
			Detail: "The Jellyfin server did not give the picture."}
	case err != nil:
		return err
	}
	header := w.Header()
	header.Set("ETag", picture.ETag)
	header.Set("Cache-Control", keepUntagged)
	if ref.Tag != "" {
		header.Set("Cache-Control", keepTagged)
	}
	if holds(r.Header.Get("If-None-Match"), picture.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	header.Set("Content-Type", picture.ContentType)
	header.Set("Content-Length", strconv.Itoa(len(picture.Body)))
	_, err = w.Write(picture.Body)
	return err
}

// holds reports whether the If-None-Match header names the validator.
func holds(header, etag string) bool {
	for candidate := range strings.SplitSeq(header, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == etag || candidate == "*" {
			return true
		}
	}
	return false
}

type clearedResponse struct {
	Removed int `json:"removed"`
}

func (d Deps) clearCache(w http.ResponseWriter, r *http.Request) error {
	if d.Images == nil {
		return errImagesUnavailable
	}
	if r.URL.Query().Get("kind") != "images" {
		return &inbound.Problem{Status: http.StatusBadRequest, Code: "invalid_request", Detail: "kind must be images."}
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: "images"})
	removed, err := d.Images.Clear(r.Context())
	if err != nil {
		return err
	}
	return inbound.WriteJSON(w, http.StatusOK, clearedResponse{Removed: removed})
}
