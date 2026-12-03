package web

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/inbound"
)

// maxNames bounds the table of names sign-in is counted under.
const maxNames = 10_000

// Sign-in is counted by address in the route table and by name here, since the
// name is in the body. Setup is counted by address.
var (
	signInLimit = inbound.Limit{Requests: 10, Per: 15 * time.Minute}
	setupLimit  = inbound.Limit{Requests: 5, Per: time.Hour}
)

type signedResponse struct {
	CSRFToken string `json:"csrfToken"`
	Redirect  string `json:"redirect,omitempty"`
}

// refusals are the answers to what auth.Service refuses.
var refusals = map[error]inbound.Problem{
	auth.ErrSetupToken:  {Status: http.StatusForbidden, Code: "setup_token_invalid", Detail: "The setup token is not the one printed at startup."},
	auth.ErrOwnerExists: {Status: http.StatusConflict, Code: "already_set_up", Detail: "The owner account already exists."},
	auth.ErrCredentials: {Status: http.StatusUnauthorized, Code: "invalid_credentials", Detail: "The username or password is not right."},
	auth.ErrBusy:        {Status: http.StatusServiceUnavailable, Code: "busy", Detail: "Too many sign-ins at once. Try again."},
	// A session that ended between the sign-in check and the work.
	auth.ErrNoSession:      {Status: http.StatusUnauthorized, Code: "invalid_credential", Detail: "The credential is not valid."},
	auth.ErrTokensDisabled: {Status: http.StatusForbidden, Code: "tokens_disabled", Detail: "API tokens are disabled on this server."},
	auth.ErrTooManyTokens:  {Status: http.StatusConflict, Code: "too_many_tokens", Detail: "The account has the most tokens it may. Revoke one."},
	auth.ErrTokenNameTaken: {Status: http.StatusConflict, Code: "token_name_taken", Detail: "A token of this account already has that name."},
}

func invalidField(field string, cause error) error {
	return &inbound.Problem{
		Status: http.StatusBadRequest, Code: "validation_failed", Detail: "A field is not valid.",
		Errors: []inbound.FieldError{{Field: field, Code: "invalid", Message: cause.Error()}},
	}
}

// problem turns an error of auth.Service into the answer for it. passwordField
// names the request field that held a new password.
func problem(err error, passwordField string) error {
	switch {
	case errors.Is(err, auth.ErrUsername):
		return invalidField("username", auth.ErrUsername)
	case errors.Is(err, auth.ErrPasswordLength):
		return invalidField(passwordField, auth.ErrPasswordLength)
	}
	for known, answer := range refusals {
		if errors.Is(err, known) {
			return &answer
		}
	}
	return err
}

func (d Deps) setupStatus(w http.ResponseWriter, r *http.Request) error {
	complete, err := d.Auth.SetupComplete(r.Context())
	if err != nil {
		return err // never "setup is needed" when it cannot be told
	}
	return inbound.WriteJSON(w, http.StatusOK, struct {
		Required bool `json:"required"`
	}{!complete})
}

func (d Deps) createOwner(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		SetupToken string `json:"setupToken"`
		Username   string `json:"username"`
		Password   string `json:"password"`
	}
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	inbound.Annotate(r.Context(), inbound.Subject{Method: "setup"})
	id, err := d.Auth.CreateOwner(r.Context(), in.SetupToken, in.Username, in.Password)
	if err != nil {
		return problem(err, "password")
	}
	inbound.Annotate(r.Context(), inbound.Subject{AccountID: id})
	return inbound.WriteJSON(w, http.StatusCreated, struct {
		AccountID int64 `json:"accountId"`
	}{id})
}

func (d Deps) signIn(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Redirect string `json:"redirect"`
	}
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	inbound.Annotate(r.Context(), inbound.Subject{Method: "password"})
	// Counted whether or not the account exists, so a refusal says nothing
	// about which names do. A name no account can have is counted by address
	// only.
	if name, err := auth.NormalizeUsername(in.Username); err == nil {
		if wait := d.signInByName.Take(name); wait > 0 {
			return inbound.RateLimited(wait)
		}
	}
	from := inbound.ClientFrom(r.Context()).Addr
	signed, err := d.Auth.SignIn(r.Context(), in.Username, in.Password, from)
	inbound.Annotate(r.Context(), inbound.Subject{AccountID: signed.AccountID})
	if err != nil {
		if errors.Is(err, auth.ErrCredentials) {
			d.logFailedSignIn(r)
		}
		return problem(err, "password")
	}
	// The name matched an account, so it is not a password typed by mistake.
	if name, err := auth.NormalizeUsername(in.Username); err == nil {
		d.Logger.Info("signed in", "request_id", inbound.RequestID(r.Context()), "username", name)
	}
	d.setCookie(w, signed)
	return inbound.WriteJSON(w, http.StatusOK, signedResponse{d.Auth.CSRFToken(signed.Token), auth.RedirectPath(in.Redirect)})
}

// logFailedSignIn writes the line a tool that bans addresses reads. The name
// that was tried is left out: people type passwords into the name field.
func (d Deps) logFailedSignIn(r *http.Request) {
	if !d.LogSignInAddress {
		d.Logger.Warn("failed sign-in", "request_id", inbound.RequestID(r.Context()))
		return
	}
	d.Logger.Warn("failed sign-in", "request_id", inbound.RequestID(r.Context()),
		"address", inbound.ClientFrom(r.Context()).Addr.String())
}

func (d Deps) signOut(w http.ResponseWriter, r *http.Request) error {
	if err := d.Auth.SignOut(r.Context(), d.sessionToken(r)); err != nil {
		return err
	}
	d.setCookie(w, auth.Signed{})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (d Deps) changePassword(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := inbound.DecodeJSON(r, &in); err != nil {
		return err
	}
	account := inbound.PrincipalFrom(r.Context()).AccountID
	inbound.Annotate(r.Context(), inbound.Subject{Target: "account " + strconv.FormatInt(account, 10)})
	signed, err := d.Auth.ChangePassword(r.Context(), account,
		in.CurrentPassword, in.NewPassword, inbound.ClientFrom(r.Context()).Addr)
	if errors.Is(err, auth.ErrCredentials) {
		// Not 401: the session is good, and a client must not drop it.
		return &inbound.Problem{Status: http.StatusForbidden, Code: "wrong_password", Detail: "The current password is not right."}
	}
	if err != nil {
		return problem(err, "newPassword")
	}
	d.setCookie(w, signed)
	return inbound.WriteJSON(w, http.StatusOK, signedResponse{CSRFToken: d.Auth.CSRFToken(signed.Token)})
}
