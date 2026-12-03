package web

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/domain/authz"
	"github.com/vavallee/tallyfin/internal/inbound"
)

type tokenResponse struct {
	ID              int64         `json:"id"`
	Name            string        `json:"name"`
	PublicID        string        `json:"publicId"`
	Scopes          []authz.Scope `json:"scopes"`
	CreatedAt       time.Time     `json:"createdAt"`
	ExpiresAt       *time.Time    `json:"expiresAt,omitempty"` // absent: never
	LastUsedAt      *time.Time    `json:"lastUsedAt,omitempty"`
	LastUsedAddress string        `json:"lastUsedAddress,omitempty"`
	Token           string        `json:"token,omitempty"` // once, when created
}

func describeToken(t auth.Token) tokenResponse {
	out := tokenResponse{
		ID: t.ID, Name: t.Name, PublicID: t.PublicID, Scopes: t.Scopes,
		CreatedAt: t.Created, ExpiresAt: t.Expires, LastUsedAt: t.LastUsed,
	}
	if t.LastUsedAddress.IsValid() {
		out.LastUsedAddress = t.LastUsedAddress.String()
	}
	return out
}

func tokenTarget(id int64) string { return "token " + strconv.FormatInt(id, 10) }

func (d Deps) listTokens(w http.ResponseWriter, r *http.Request) error {
	tokens, err := d.Auth.Tokens(r.Context(), inbound.PrincipalFrom(r.Context()).AccountID)
	if err != nil {
		return err
	}
	items := make([]tokenResponse, len(tokens))
	for i, token := range tokens {
		items[i] = describeToken(token)
	}
	// One account's tokens fit in one page.
	return inbound.WriteJSON(w, http.StatusOK, inbound.NewList(items, ""))
}

func (d Deps) createToken(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name          string        `json:"name"`
		Scopes        []authz.Scope `json:"scopes"`
		ExpiresInDays int           `json:"expiresInDays"`
		NeverExpires  bool          `json:"neverExpires"`
	}
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	text, token, err := d.Auth.CreateToken(r.Context(), d.sessionToken(r), auth.TokenSpec{
		Name: in.Name, Scopes: in.Scopes, Days: in.ExpiresInDays, NeverExpires: in.NeverExpires,
	})
	if err != nil {
		return tokenProblem(err)
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: tokenTarget(token.ID)})
	out := describeToken(token)
	out.Token = text
	return inbound.WriteJSON(w, http.StatusCreated, out)
}

// tokenProblem is the answer for what auth.Service refuses about a token.
func tokenProblem(err error) error {
	for refused, field := range map[error]string{
		auth.ErrTokenName: "name", auth.ErrTokenScopes: "scopes", auth.ErrTokenExpiry: "expiresInDays",
	} {
		if errors.Is(err, refused) {
			return invalidField(field, refused)
		}
	}
	return problem(err, "")
}

func (d Deps) revokeToken(w http.ResponseWriter, r *http.Request) error {
	notFound := &inbound.Problem{Status: http.StatusNotFound, Code: "not_found"}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return notFound
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: tokenTarget(id)})
	err = d.Auth.RevokeToken(r.Context(), inbound.PrincipalFrom(r.Context()).AccountID, id)
	if errors.Is(err, auth.ErrNoToken) {
		return notFound // also another account's token
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
