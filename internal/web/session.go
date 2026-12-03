package web

import (
	"net/http"

	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// CSRFHeader carries the CSRF token of a session.
const CSRFHeader = "X-CSRF-Token"

// Authenticate reads the session cookie. It is inbound.Config.Authenticate.
func (d Deps) Authenticate(*http.Request) (authz.Principal, error) { return authz.Principal{}, nil }

// VerifyCSRF is inbound.Config.VerifyCSRF.
func (d Deps) VerifyCSRF(*http.Request) bool { return false }
