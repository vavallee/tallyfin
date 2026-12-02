// Package store is an adapter: SQL drivers are allowed here.
package store

import (
	"database/sql"

	"github.com/jackc/pgx/v5"
)

// Name exists so importers have something to refer to.
const Name = "store"

var (
	_ = sql.ErrNoRows
	_ = pgx.Version
)
