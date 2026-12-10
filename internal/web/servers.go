package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/servers"
	"github.com/vavallee/tallyfin/internal/serversync"
)

const plaintextWarning = "plaintext_to_public_address"

type thresholdsResponse struct {
	MinResumePct             int `json:"minResumePct"`
	MaxResumePct             int `json:"maxResumePct"`
	MinResumeDurationSeconds int `json:"minResumeDurationSeconds"`
	MinAudiobookResume       int `json:"minAudiobookResume"`
	MaxAudiobookResume       int `json:"maxAudiobookResume"`
}

// serverResponse has no field for the API key: it is write-only.
type serverResponse struct {
	ID           int64              `json:"id"`
	Name         string             `json:"name"`
	URL          string             `json:"url"`
	DeepLinkURL  string             `json:"deepLinkUrl,omitempty"`
	JellyfinID   string             `json:"jellyfinId"`
	ServerName   string             `json:"serverName"`
	Version      string             `json:"version"`
	Thresholds   thresholdsResponse `json:"thresholds"`
	LocalSubnets []string           `json:"localSubnets"`
	Warnings     []string           `json:"warnings"`
	CreatedAt    time.Time          `json:"createdAt"`
}

// serverRoutes: a viewer may read; only an admin, or a token with
// servers:write, may change a server or make Tallyfin call one.
func (d Deps) serverRoutes() []inbound.Route {
	read := func(path string, handle inbound.Handler) inbound.Route {
		return inbound.Route{
			Method: http.MethodGet, Path: path, Handle: handle,
			Roles: []authz.Role{authz.Viewer}, Scope: "settings:read", Data: authz.NoData,
		}
	}
	write := func(method, path, audit string, handle inbound.Handler) inbound.Route {
		return inbound.Route{
			Method: method, Path: path, Handle: handle,
			Scope: "servers:write", Data: authz.NoData, Audit: audit,
		}
	}
	return []inbound.Route{
		read("/api/v1/servers", d.listServers),
		write(http.MethodPost, "/api/v1/servers", "server.created", d.addServer),
		read("/api/v1/servers/{id}", d.getServer),
		write(http.MethodPatch, "/api/v1/servers/{id}", "server.updated", d.updateServer),
		write(http.MethodDelete, "/api/v1/servers/{id}", "server.deleted", d.deleteServer),
		write(http.MethodPost, "/api/v1/servers/{id}/test", "server.tested", d.testServer),
		read("/api/v1/servers/{id}/status", d.serverStatus),
		write(http.MethodPost, "/api/v1/servers/{id}/sync", "server.synced", d.syncServer),
		write(http.MethodPost, "/api/v1/libraries/{id}/resync", "library.resynced", d.resyncLibrary),
	}
}

func describeServer(s servers.Server) serverResponse {
	out := serverResponse{
		ID: s.ID, Name: s.Name, URL: s.URL, DeepLinkURL: s.DeepLinkURL, JellyfinID: s.SystemID,
		ServerName: s.ServerName, Version: s.Version, Thresholds: thresholdsResponse(s.Thresholds),
		LocalSubnets: append([]string{}, s.LocalSubnets...), Warnings: []string{}, CreatedAt: s.Created,
	}
	if s.PlaintextPublic {
		out.Warnings = append(out.Warnings, plaintextWarning)
	}
	return out
}

func serverProblem(err error) error {
	var invalid *servers.Invalid
	var failed *servers.Unreachable
	switch {
	case errors.As(err, &invalid):
		return &inbound.Problem{
			Status: http.StatusBadRequest, Code: "validation_failed", Detail: "A field is not valid.",
			Errors: []inbound.FieldError{{Field: invalid.Field, Code: "invalid", Message: invalid.Message}},
		}
	case errors.As(err, &failed):
		field := "url"
		if failed.Outcome == "credential_rejected" {
			field = "apiKey"
		}
		return &inbound.Problem{
			Status: http.StatusUnprocessableEntity, Code: "connection_failed", Detail: "Nothing was saved.",
			Errors: []inbound.FieldError{{Field: field, Code: string(failed.Outcome), Message: failed.Message}},
		}
	}
	for refused, answer := range map[error]inbound.Problem{
		servers.ErrNotFound:            {Status: http.StatusNotFound, Code: "not_found"},
		servers.ErrExists:              {Status: http.StatusConflict, Code: "server_exists"},
		servers.ErrDifferentServer:     {Status: http.StatusConflict, Code: "different_server"},
		servers.ErrHasHistory:          {Status: http.StatusConflict, Code: "server_has_history"},
		jellyfin.ErrUnsupportedVersion: {Status: http.StatusUnprocessableEntity, Code: "unsupported_version"},
	} {
		if errors.Is(err, refused) {
			answer.Detail = refused.Error() + "."
			return &answer
		}
	}
	return err
}

func serverTarget(id int64) string { return "server " + strconv.FormatInt(id, 10) }

// serverID reads the path; what is not a number names no server.
func serverID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, serverProblem(servers.ErrNotFound)
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: serverTarget(id)})
	return id, nil
}

func (d Deps) listServers(w http.ResponseWriter, r *http.Request) error {
	all, err := d.Servers.List(r.Context())
	if err != nil {
		return err
	}
	items := make([]serverResponse, len(all))
	for i, server := range all {
		items[i] = describeServer(server)
	}
	// A handful of servers fits in one page.
	return inbound.WriteJSON(w, http.StatusOK, inbound.NewList(items, ""))
}

func (d Deps) addServer(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name        string `json:"name"`
		URL         string `json:"url"`
		APIKey      string `json:"apiKey"`
		DeepLinkURL string `json:"deepLinkUrl"`
	}
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	server, err := d.Servers.Add(r.Context(), servers.Input(in))
	if err != nil {
		return serverProblem(err)
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: serverTarget(server.ID)})
	d.syncOnConnect(r.Context(), server.ID)
	return inbound.WriteJSON(w, http.StatusCreated, describeServer(server))
}

func (d Deps) getServer(w http.ResponseWriter, r *http.Request) error {
	id, err := serverID(r)
	if err != nil {
		return err
	}
	server, err := d.Servers.Get(r.Context(), id)
	if err != nil {
		return serverProblem(err)
	}
	return inbound.WriteJSON(w, http.StatusOK, describeServer(server))
}

func (d Deps) updateServer(w http.ResponseWriter, r *http.Request) error {
	id, err := serverID(r)
	if err != nil {
		return err
	}
	var in struct {
		Name        *string `json:"name"`
		URL         *string `json:"url"`
		APIKey      *string `json:"apiKey"`
		DeepLinkURL *string `json:"deepLinkUrl"`
	}
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	server, err := d.Servers.Update(r.Context(), id, servers.Change(in))
	if err != nil {
		return serverProblem(err)
	}
	if in.APIKey != nil {
		d.syncOnConnect(r.Context(), id)
	}
	return inbound.WriteJSON(w, http.StatusOK, describeServer(server))
}

func (d Deps) deleteServer(w http.ResponseWriter, r *http.Request) error {
	id, err := serverID(r)
	if err != nil {
		return err
	}
	if err := d.Servers.Delete(r.Context(), id); err != nil {
		return serverProblem(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (d Deps) testServer(w http.ResponseWriter, r *http.Request) error {
	id, err := serverID(r)
	if err != nil {
		return err
	}
	result, err := d.Servers.Test(r.Context(), id)
	if err != nil {
		return serverProblem(err)
	}
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Outcome    string `json:"outcome"`
		Detail     string `json:"detail,omitempty"`
		Version    string `json:"version,omitempty"`
		ServerName string `json:"serverName,omitempty"`
	}(result))
}

// optionalTime leaves out a moment that never came.
func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (d Deps) serverStatus(w http.ResponseWriter, r *http.Request) error {
	id, err := serverID(r)
	if err != nil {
		return err
	}
	status, err := d.Servers.Status(r.Context(), id)
	if err != nil {
		return serverProblem(err)
	}
	outcome := string(status.Outcome)
	if outcome == "" {
		outcome = "unknown"
	}
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Outcome       string     `json:"outcome"`
		LastSuccessAt *time.Time `json:"lastSuccessAt,omitempty"`
		LastFailureAt *time.Time `json:"lastFailureAt,omitempty"`
		HeldUntil     *time.Time `json:"heldUntil,omitempty"`
	}{outcome, optionalTime(status.LastSuccess), optionalTime(status.LastFailure), optionalTime(status.HoldUntil)})
}

// syncOnConnect queues a sync of a server just connected. The server is saved
// whether or not that works, and the schedule would catch up.
func (d Deps) syncOnConnect(ctx context.Context, id int64) {
	if _, err := d.Sync.Request(ctx, id, ""); err != nil {
		d.Logger.Warn("sync not queued", "server", id, "error", err)
	}
}

// syncServer queues a read of the server's users or libraries. queued is false
// when one is already waiting or running.
func (d Deps) syncServer(w http.ResponseWriter, r *http.Request) error {
	id, err := serverID(r)
	if err != nil {
		return err
	}
	kind := r.URL.Query().Get("kind")
	if kind != serversync.Users && kind != serversync.Libraries {
		return invalidField("kind", errors.New("kind is users or libraries"))
	}
	queued, err := d.Sync.Request(r.Context(), id, kind)
	if err != nil {
		return serverProblem(err)
	}
	return writeQueued(w, queued)
}

// resyncLibrary queues a full read of one library, files included. It is what
// deletes the media information cache (SCOPE.md 3.6).
func (d Deps) resyncLibrary(w http.ResponseWriter, r *http.Request) error {
	notFound := &inbound.Problem{Status: http.StatusNotFound, Code: "not_found", Detail: "No such library."}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return notFound
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: "library:" + strconv.FormatInt(id, 10)})
	queued, err := d.Catalogue.Resync(r.Context(), id)
	if errors.Is(err, catalogue.ErrNotFound) {
		return notFound
	}
	if err != nil {
		return err
	}
	return writeQueued(w, queued)
}

// writeQueued says a job was accepted. queued is false when one is already
// waiting or running.
func writeQueued(w http.ResponseWriter, queued bool) error {
	return inbound.WriteJSON(w, http.StatusAccepted, struct {
		Queued bool `json:"queued"`
	}{queued})
}
