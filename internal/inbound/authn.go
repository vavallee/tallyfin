package inbound

import (
	"context"
	"errors"

	"github.com/vavallee/tallyfin/internal/domain/authz"
)

// ErrBadCredential is returned by Config.Authenticate for a credential that is
// unknown, revoked or expired.
var ErrBadCredential = errors.New("the credential is not valid")

// PrincipalFrom returns who sent the request ctx belongs to.
func PrincipalFrom(context.Context) authz.Principal { return authz.Principal{} }
