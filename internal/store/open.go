// Package store is the PostgreSQL adapter: every SQL statement lives here.
package store

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// statementTimeout bounds every statement the application runs (C18), in
// milliseconds. roles.sql sets the same on the app role.
const statementTimeout = "30000"

//go:embed sql/roles.sql
var rolesSQL string

// RolesSQL is the superuser script that creates the optional three roles.
func RolesSQL() string { return rolesSQL }

// Open connects to the database at url. Its errors do not contain the password.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse the database URL: %w", err)
	}
	params := cfg.ConnConfig.RuntimeParams
	for name, value := range map[string]string{"statement_timeout": statementTimeout, "application_name": "tallyfin"} {
		if params[name] == "" {
			params[name] = value
		}
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	return pool, nil
}
