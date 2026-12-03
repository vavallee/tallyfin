package retention_test

import (
	"errors"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
)

func asPg(err error, target **pgconn.PgError) bool { return errors.As(err, target) }

func session(_ *fixture, from netip.Addr) auth.NewSession {
	return auth.NewSession{
		Token: mac.Sum{KeyID: "k", MAC: []byte("s")}, AccountID: 1, Address: from,
		Created: time.Now(), Expires: time.Now().Add(time.Hour),
	}
}
