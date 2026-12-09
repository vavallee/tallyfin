package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/domain/play"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/ingest"
	"github.com/vavallee/tallyfin/internal/live"
)

const (
	defaultRevalidate = 30 * time.Second
	// heartbeat keeps proxies from closing a stream nothing is sent on.
	heartbeat = 15 * time.Second
	// writeWindow is how long one write to a stream may take; a stream has no
	// overall write deadline.
	writeWindow = 10 * time.Second
	// retryAfter is what a browser waits before it reconnects, in milliseconds.
	retryAfter = 3000

	maxStopMessage = 500
)

// Activity is the part of the ingest service the live routes use.
type Activity interface {
	Activity() []ingest.Activity
	Stop(ctx context.Context, playID, message string) error
	CloseOpen(ctx context.Context, serverID int64) (int, error)
}

// Links says which Jellyfin users an account is linked to: their upstream ids,
// by server.
type Links interface {
	Linked(ctx context.Context, accountID int64) (map[int64]map[string]bool, error)
	// Played reports whether one of them has played the item.
	Played(ctx context.Context, accountID, serverID int64, item string) (bool, error)
}

func (d Deps) activityRoutes() []inbound.Route {
	reading := func(path string, stream bool, handle inbound.Handler) inbound.Route {
		return inbound.Route{
			Method: http.MethodGet, Path: path, Handle: handle, Stream: stream,
			Roles: []authz.Role{authz.Viewer, authz.User}, Scope: "activity:read", Data: authz.OwnData,
		}
	}
	return []inbound.Route{
		reading("/api/v1/activity", false, d.listActivity),
		reading("/api/v1/events", true, d.events),
		{Method: http.MethodPost, Path: "/api/v1/activity/{id}/stop", Handle: d.stopPlay, BodyCap: 2 << 10,
			Scope: "sessions:control", Data: authz.AllData, Audit: "play.stop_requested"},
		{Method: http.MethodPost, Path: "/api/v1/maintenance/close-open-plays", Handle: d.closeOpenPlays, BodyCap: 256,
			Scope: "sessions:control", Data: authz.NoData, Audit: "play.open_closed"},
	}
}

var errLiveUnavailable = &inbound.Problem{Status: http.StatusServiceUnavailable, Code: "live_unavailable",
	Detail: "Live activity is not available."}

// scope is who may be told of which play: everyone for an account that may see
// every user, and for a user the plays of the Jellyfin users linked to the
// account. The plays of a user nobody is linked to are no one's.
func (d Deps) scope(ctx context.Context, p authz.Principal) (live.Filter, error) {
	if p.Role != authz.User {
		return func(live.Event) bool { return true }, nil
	}
	if d.Links == nil {
		return func(live.Event) bool { return false }, nil
	}
	linked, err := d.Links.Linked(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	return func(e live.Event) bool { return e.User != "" && linked[e.Server][e.User] }, nil
}

type streamResponse struct {
	PlayMethod        string   `json:"playMethod,omitempty"`
	Container         string   `json:"container,omitempty"`
	DeliveredFormat   string   `json:"deliveredContainer,omitempty"`
	Video             string   `json:"video,omitempty"`
	Audio             string   `json:"audio,omitempty"`
	Subtitle          string   `json:"subtitle,omitempty"`
	TranscodeReasons  []string `json:"transcodeReasons,omitempty"`
	BitsPerSecond     *int64   `json:"bitsPerSecond,omitempty"`
	BitrateIsEstimate bool     `json:"bitrateIsEstimate,omitempty"`
}

type activityResponse struct {
	ID              string         `json:"id"`
	ServerID        int64          `json:"serverId"`
	UserID          string         `json:"userId"`
	UserName        string         `json:"userName,omitempty"`
	ItemID          string         `json:"itemId"`
	Title           string         `json:"title,omitempty"`
	Snapshot        ingest.Title   `json:"snapshot"`
	Client          string         `json:"client,omitempty"`
	DeviceName      string         `json:"deviceName,omitempty"`
	DeviceType      string         `json:"deviceType,omitempty"`
	Network         string         `json:"network,omitempty"`
	State           string         `json:"state"`
	StartedAt       time.Time      `json:"startedAt"`
	PositionSeconds int64          `json:"positionSeconds"`
	RuntimeSeconds  int64          `json:"runtimeSeconds,omitempty"`
	Stream          streamResponse `json:"stream"`
	StopRequestedAt *time.Time     `json:"stopRequestedAt,omitempty"`
}

// activityBody is a play as shown. It carries no address: the network class is
// what live activity needs.
func activityBody(a ingest.Activity) activityResponse {
	p := a.Play
	out := activityResponse{
		ID: p.ID, ServerID: a.Server, UserID: p.UserID, UserName: a.Description.UserName, ItemID: p.ItemID,
		Title: a.Description.Title, Snapshot: a.Description.Snapshot, Client: a.Description.Client,
		DeviceName: a.Description.DeviceName, DeviceType: a.Description.DeviceType, Network: string(p.Network),
		State: "playing", StartedAt: p.StartedAt, PositionSeconds: int64(p.Now.Position.Seconds()),
		RuntimeSeconds: int64(p.Runtime.Seconds()),
		Stream: streamResponse{
			PlayMethod: p.Segment.PlayMethod, Container: p.Segment.Container, DeliveredFormat: p.Segment.DeliveredContainer,
			Video: decision(p.Segment.Video), Audio: decision(p.Segment.Audio), Subtitle: decision(p.Segment.Subtitle),
			TranscodeReasons: p.Segment.TranscodeReasons, BitsPerSecond: p.Segment.Bitrate,
			BitrateIsEstimate: p.Segment.Bitrate != nil,
		},
	}
	if p.Paused {
		out.State = "paused"
	}
	if !a.StopRequested.IsZero() {
		out.StopRequestedAt = &a.StopRequested
	}
	return out
}

func decision(s *play.Selected) string {
	if s == nil {
		return ""
	}
	return string(s.Decision)
}

func (d Deps) listActivity(w http.ResponseWriter, r *http.Request) error {
	if d.Activity == nil {
		return errLiveUnavailable
	}
	allowed, err := d.scope(r.Context(), inbound.PrincipalFrom(r.Context()))
	if err != nil {
		return err
	}
	var items []activityResponse
	for _, a := range d.Activity.Activity() {
		if allowed(live.Event{Server: a.Server, User: a.Play.UserID}) {
			items = append(items, activityBody(a))
		}
	}
	return inbound.WriteJSON(w, http.StatusOK, inbound.NewList(items, ""))
}

type eventBody struct {
	Type string            `json:"type"`
	Play *activityResponse `json:"play,omitempty"`
}

// events streams what happens to plays as Server-Sent Events. It asks again
// who the caller is on every revalidation, so a revoked session or token, a
// change of role and a change of linked users take effect on a stream that is
// already open.
func (d Deps) events(w http.ResponseWriter, r *http.Request) error {
	if d.Broker == nil {
		return errLiveUnavailable
	}
	filter, err := d.scope(r.Context(), inbound.PrincipalFrom(r.Context()))
	if err != nil {
		return err
	}
	var after *live.Position
	if last := r.Header.Get("Last-Event-ID"); last != "" {
		position, known := live.ParsePosition(last)
		if !known {
			position = live.Position{} // an epoch no broker has, so a resync
		}
		after = &position
	}
	sub := d.Broker.Subscribe(filter, after)
	defer sub.Close()

	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	out := &sseWriter{w: w, rc: http.NewResponseController(w)}
	if out.raw(fmt.Sprintf("retry: %d\n\n", retryAfter)) != nil {
		return nil
	}

	revalidate := cmpDuration(d.Revalidate, defaultRevalidate)
	check, beat := time.NewTicker(revalidate), time.NewTicker(heartbeat)
	defer check.Stop()
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case e, open := <-sub.Events():
			if !open || out.event(e) != nil {
				return nil
			}
		case <-beat.C:
			if out.raw(": keep-alive\n\n") != nil {
				return nil
			}
		case <-check.C:
			next, stillAllowed := d.revalidated(r)
			if !stillAllowed {
				return nil
			}
			sub.SetFilter(next)
		}
	}
}

// eventsRoute is the declaration a stream is held to for as long as it is open.
var eventsRoute = authz.Route{
	Method: http.MethodGet, Path: "/api/v1/events", Roles: []authz.Role{authz.Viewer, authz.User},
	Scope: "activity:read", Data: authz.OwnData,
}

// revalidated asks again who sent the request of an open stream. It returns
// the filter for what that caller may see now, and false when the caller may
// no longer have the stream at all.
func (d Deps) revalidated(r *http.Request) (live.Filter, bool) {
	again, err := d.Authenticate(r)
	if err != nil || again.Anonymous() || authz.Decide(again, eventsRoute) != authz.Allow {
		return nil, false
	}
	filter, err := d.scope(r.Context(), again)
	return filter, err == nil
}

func cmpDuration(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

// sseWriter writes the stream's lines, extending the write deadline for each.
type sseWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func (s *sseWriter) raw(text string) error {
	// A writer that cannot set a deadline (a test recorder) is not an error.
	_ = s.rc.SetWriteDeadline(time.Now().Add(writeWindow))
	if _, err := s.w.Write([]byte(text)); err != nil {
		return err
	}
	return s.rc.Flush()
}

func (s *sseWriter) event(e live.Event) error {
	body := eventBody{Type: e.Type}
	if a, ok := e.Data.(ingest.Activity); ok {
		shown := activityBody(a)
		body.Play = &shown
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return s.raw("id: " + e.Position.String() + "\nevent: " + e.Type + "\ndata: " + string(data) + "\n\n")
}

type stopRequest struct {
	Message string `json:"message"`
}

type stopResponse struct {
	// Status is always "stop_requested": Jellyfin answers 204 whether or not
	// the client obeys, so whether the play stopped is seen in the next
	// snapshot, which closes the play or says the stop was ignored.
	Status string `json:"status"`
}

func (d Deps) stopPlay(w http.ResponseWriter, r *http.Request) error {
	if d.Activity == nil {
		return errLiveUnavailable
	}
	var in stopRequest
	if r.ContentLength != 0 {
		if err := inbound.DecodeJSON(r, &in); err != nil {
			return err
		}
	}
	if len([]rune(in.Message)) > maxStopMessage {
		return &inbound.Problem{Status: http.StatusBadRequest, Code: "invalid_body", Detail: "The message is too long.",
			Errors: []inbound.FieldError{{Field: "message", Code: "too_long"}}}
	}
	id := r.PathValue("id")
	inbound.Annotate(r.Context(), inbound.Subject{Target: "play " + id})
	switch err := d.Activity.Stop(r.Context(), id, in.Message); {
	case errors.Is(err, ingest.ErrNoPlay):
		return &inbound.Problem{Status: http.StatusNotFound, Code: "play_not_found", Detail: "That play is not open."}
	case err != nil:
		d.Logger.Warn("a stop could not be requested", "play", id, "error", err)
		return &inbound.Problem{Status: http.StatusBadGateway, Code: "upstream_unreachable",
			Detail: "The Jellyfin server could not be asked to stop the play."}
	}
	return inbound.WriteJSON(w, http.StatusAccepted, stopResponse{Status: "stop_requested"})
}

type closeRequest struct {
	ServerID int64 `json:"serverId"`
}

type closeResponse struct {
	Closed int `json:"closed"`
}

// closeOpenPlays closes the open plays of one server, for plays that a server
// that lost a session left open.
func (d Deps) closeOpenPlays(w http.ResponseWriter, r *http.Request) error {
	if d.Activity == nil {
		return errLiveUnavailable
	}
	var in closeRequest
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	if in.ServerID < 1 {
		return &inbound.Problem{Status: http.StatusBadRequest, Code: "invalid_body", Detail: "A server is needed.",
			Errors: []inbound.FieldError{{Field: "serverId", Code: "required"}}}
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: "server " + strconv.FormatInt(in.ServerID, 10)})
	closed, err := d.Activity.CloseOpen(r.Context(), in.ServerID)
	if errors.Is(err, ingest.ErrNotHeld) {
		return &inbound.Problem{Status: http.StatusConflict, Code: "server_not_read_here",
			Detail: "This process is not reading that server."}
	}
	if err != nil {
		return err
	}
	return inbound.WriteJSON(w, http.StatusOK, closeResponse{Closed: closed})
}
