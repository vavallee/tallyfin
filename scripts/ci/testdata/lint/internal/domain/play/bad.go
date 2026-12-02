package play

import (
	"database/sql" // want "depguard"
	"net/http"     // want "depguard"

	"github.com/jackc/pgx/v5"                        // want "depguard"
	"github.com/vavallee/tallyfin/internal/jellyfin" // want "depguard"
	"github.com/vavallee/tallyfin/internal/store"    // want "depguard"
)

var (
	_ = sql.ErrNoRows
	_ = http.MethodGet
	_ = pgx.Version
	_ = jellyfin.Name
	_ = store.Name
)
