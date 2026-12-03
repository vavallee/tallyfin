package web

import (
	"net/http"

	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

type meResponse struct {
	AccountID int64         `json:"accountId"`
	Role      authz.Role    `json:"role"`
	Owner     bool          `json:"owner"`
	Method    authz.Method  `json:"method"`
	Scopes    []authz.Scope `json:"scopes"` // of the token; empty for a session
	Routes    []Endpoint    `json:"routes"`
	CSRFToken string        `json:"csrfToken,omitempty"` // for a session
}

// me tells the caller who they are and what they may call, answered by the
// same function that enforces it.
func (d Deps) me(w http.ResponseWriter, r *http.Request, table []inbound.Route) error {
	p := inbound.PrincipalFrom(r.Context())
	answer := meResponse{
		AccountID: p.AccountID, Role: p.Role, Owner: p.Owner, Method: p.Method,
		Scopes: append([]authz.Scope{}, p.Scopes...), Routes: Permitted(p, table),
	}
	if p.Method == authz.Session {
		answer.CSRFToken = d.Auth.CSRFToken(d.sessionToken(r))
	}
	return inbound.WriteJSON(w, http.StatusOK, answer)
}
