package web

import (
	"net/http"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/history"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/statistics"
)

// entity narrows a query to the library, user or item the path names.
type entity func(r *http.Request, q *history.Query) error

func ofLibrary(r *http.Request, q *history.Query) (err error) {
	q.Library, err = serverID(r)
	return err
}

func ofUser(r *http.Request, q *history.Query) (err error) {
	q.UserID, err = serverID(r)
	return err
}

// ofItem takes a Jellyfin item id.
func ofItem(r *http.Request, q *history.Query) error {
	if q.Within = r.PathValue("id"); !anyText(q.Within) {
		return invalidField("id", errNotValid)
	}
	return nil
}

// entityQuery is the counted, ended plays of one thing that the caller may see.
func (d Deps) entityQuery(r *http.Request, of entity) (history.Query, error) {
	p := &params{values: r.URL.Query()}
	q := history.Query{
		Account: scopeAccount(inbound.PrincipalFrom(r.Context())), Counted: history.CountedOnly,
		Server:          p.number("serverId", 0, 1, 1<<62),
		Grouping:        p.boolean("grouping", d.groupByDefault(r.Context())),
		IncludeArchived: p.boolean("includeArchived", false),
	}
	if p.bad != "" {
		return q, p.problem()
	}
	return q, of(r, &q)
}

// windows are the spans of the statistics of one thing (TT "global stats").
var windows = []struct {
	name string
	span time.Duration // zero for all time
}{{"24h", 24 * time.Hour}, {"7d", 7 * 24 * time.Hour}, {"30d", 30 * 24 * time.Hour}, {"all", 0}}

type windowResponse struct {
	Window     string `json:"window"`
	Plays      int    `json:"plays"`
	DurationMs int64  `json:"durationMs"`
}

func (d Deps) totalsOf(of entity) inbound.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		q, err := d.entityQuery(r, of)
		if err != nil {
			return err
		}
		now := time.Now()
		since := make([]time.Time, len(windows))
		for i, window := range windows {
			if window.span != 0 {
				since[i] = now.Add(-window.span)
			}
		}
		found, err := d.Statistics.Totals(r.Context(), q, since)
		if err != nil {
			return err
		}
		out := make([]windowResponse, len(found))
		for i, t := range found {
			out[i] = windowResponse{windows[i].name, t.Plays, t.DurationMs}
		}
		return inbound.WriteJSON(w, http.StatusOK, struct {
			Windows []windowResponse `json:"windows"`
		}{out})
	}
}

// maxEntityRows bounds who or what one thing was played by or with.
const maxEntityRows = 200

func (d Deps) ranksOf(of entity, by statistics.Dimension) inbound.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		q, err := d.entityQuery(r, of)
		if err != nil {
			return err
		}
		ranks, err := d.Statistics.Ranked(r.Context(), q, by, statistics.ByPlays, false, maxEntityRows)
		if err != nil {
			return err
		}
		return inbound.WriteJSON(w, http.StatusOK, struct {
			Rows []rankResponse `json:"rows"`
		}{describeRanks(ranks)})
	}
}

func (d Deps) entityStatsRoutes() []inbound.Route {
	reading := func(path string, handle inbound.Handler) inbound.Route {
		return inbound.Route{
			Method: http.MethodGet, Path: "/api/v1/" + path, Handle: handle,
			Roles: []authz.Role{authz.Viewer, authz.User}, Scope: "stats:read", Data: authz.OwnData,
		}
	}
	return []inbound.Route{
		reading("libraries/{id}/stats", d.totalsOf(ofLibrary)),
		reading("libraries/{id}/stats/users", d.ranksOf(ofLibrary, statistics.User)),
		reading("users/{id}/stats", d.totalsOf(ofUser)),
		reading("users/{id}/stats/players", d.ranksOf(ofUser, statistics.Player)),
		reading("items/{id}/stats", d.totalsOf(ofItem)),
		reading("items/{id}/stats/users", d.ranksOf(ofItem, statistics.User)),
	}
}
