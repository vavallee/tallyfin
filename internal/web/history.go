package web

import (
	"net/http"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

func (d Deps) historyRoutes() []inbound.Route {
	return []inbound.Route{
		{Method: http.MethodPost, Path: "/api/v1/maintenance/regroup", Handle: d.regroup, BodyCap: 256,
			Scope: "history:write", Data: authz.NoData, Audit: "history.regrouped"},
	}
}

func (d Deps) regroup(w http.ResponseWriter, r *http.Request) error {
	queued, err := d.Regroup(r.Context())
	if err != nil {
		return err
	}
	return writeQueued(w, queued)
}
