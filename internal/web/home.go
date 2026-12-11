package web

import (
	"context"
	"net/http"
	"strconv"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/settings"
)

// homeLayout is how the home page is arranged (docs/SCOPE.md 3.13). It is the
// instance's, read by every role and changed through the settings.
type homeLayout struct {
	Sections        []string `json:"sections"`
	StatCards       []string `json:"statCards"`
	HiddenLibraries []int64  `json:"hiddenLibraries"`
	Days            int64    `json:"days"`
	Metric          string   `json:"metric"`
	Rows            int64    `json:"rows"`
}

// layoutReader reads settings, and remembers the first that could not be.
type layoutReader struct {
	ctx      context.Context
	settings *settings.Service
	err      error
}

func (l *layoutReader) value(key string) any {
	value, err := l.settings.Value(l.ctx, key)
	if err != nil && l.err == nil {
		l.err = err
	}
	return value
}

func (l *layoutReader) list(key string) []string {
	text, _ := l.value(key).(string)
	return settings.List(text)
}

func (l *layoutReader) number(key string) int64 {
	n, _ := l.value(key).(int64)
	return n
}

func (d Deps) getHome(w http.ResponseWriter, r *http.Request) error {
	l := &layoutReader{ctx: r.Context(), settings: d.Settings}
	out := homeLayout{
		Sections: l.list(settings.HomeSections), StatCards: l.list(settings.HomeStatCards),
		HiddenLibraries: []int64{}, Days: l.number(settings.HomeDays), Rows: l.number(settings.HomeRows),
	}
	out.Metric, _ = l.value(settings.HomeMetric).(string)
	for _, text := range l.list(settings.HomeHiddenLibraries) {
		if id, err := strconv.ParseInt(text, 10, 64); err == nil {
			out.HiddenLibraries = append(out.HiddenLibraries, id)
		}
	}
	if l.err != nil {
		return l.err
	}
	return inbound.WriteJSON(w, http.StatusOK, out)
}

func (d Deps) homeRoutes() []inbound.Route {
	return []inbound.Route{{
		Method: http.MethodGet, Path: "/api/v1/home", Handle: d.getHome,
		Roles: []authz.Role{authz.Viewer, authz.User}, Scope: "stats:read", Data: authz.NoData,
	}}
}
