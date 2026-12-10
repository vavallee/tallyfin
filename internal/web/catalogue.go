package web

import (
	"net/http"

	"github.com/vavallee/tallyfin/internal/catalogue"
	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

type matchResponse struct {
	ItemID string `json:"itemId"`
	Name   string `json:"name"`
	Path   string `json:"path"`
}

type ambiguityResponse struct {
	ServerID   int64           `json:"serverId"`
	Kind       string          `json:"kind"`
	Item       matchResponse   `json:"item"`
	Plays      int             `json:"plays"`
	Candidates []matchResponse `json:"candidates"`
}

// catalogueRoutes are for administrators only: they show paths on the server.
func (d Deps) catalogueRoutes() []inbound.Route {
	return []inbound.Route{
		{Method: http.MethodGet, Path: "/api/v1/catalogue/ambiguous-matches", Handle: d.ambiguousMatches,
			Scope: "catalogue:read", Data: authz.NoData},
	}
}

func describeMatch(m catalogue.Match) matchResponse {
	return matchResponse{ItemID: m.ItemID, Name: m.Name, Path: m.Path}
}

// ambiguousMatches lists removed items whose history more than one item could
// take (SCOPE.md 3.6).
func (d Deps) ambiguousMatches(w http.ResponseWriter, r *http.Request) error {
	found, err := d.Catalogue.Ambiguous(r.Context())
	if err != nil {
		return err
	}
	items := make([]ambiguityResponse, len(found))
	for i, a := range found {
		items[i] = ambiguityResponse{
			ServerID: a.Server, Kind: a.Kind, Item: describeMatch(a.Item), Plays: a.Plays,
			Candidates: make([]matchResponse, len(a.Candidates)),
		}
		for j, candidate := range a.Candidates {
			items[i].Candidates[j] = describeMatch(candidate)
		}
	}
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Items []ambiguityResponse `json:"items"`
	}{items})
}
