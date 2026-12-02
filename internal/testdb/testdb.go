// Package testdb gives each test its own PostgreSQL schema on a shared server.
//
// Tests run as the application role unless they name another one, so a missing
// or excessive grant fails a test. Set TALLYFIN_TEST_DATABASE_URL to a
// superuser URL of a throwaway database; without it these tests are skipped,
// except in CI, where they fail.
package testdb

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/store"
)

// URLEnv is deliberately not TALLYFIN_DATABASE_URL, so exporting that cannot
// point the tests at a real database.
const URLEnv = "TALLYFIN_TEST_DATABASE_URL"

// Role is a database role of the three-role profile.
type Role string

// The roles of internal/store/sql/roles.sql.
const (
	RoleOwner    Role = "tallyfin_owner"
	RoleApp      Role = "tallyfin_app"
	RoleReadOnly Role = "tallyfin_ro"
)

// password is shared by the roles of the throwaway database.
const password = "tallyfin-test-only"

const setupTimeout = time.Minute

// Schema is one test's schema, owned by RoleOwner.
type Schema struct{ Name string }

// URL returns the superuser URL of the test database.
func URL(t *testing.T) string {
	t.Helper()
	url := os.Getenv(URLEnv)
	switch {
	case url != "":
		return url
	case os.Getenv("CI") == "true":
		t.Fatalf("%s is not set; database tests must not be skipped in CI", URLEnv)
	}
	t.Skipf("%s is not set", URLEnv)
	return ""
}

// New returns a pool on a fresh, migrated schema, connected as RoleApp.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	schema := NewSchema(t)
	schema.Migrate(t)
	return schema.Pool(t, RoleApp)
}

// NewSchema creates an empty schema and drops it when the test ends.
func NewSchema(t *testing.T) *Schema {
	t.Helper()
	url := URL(t)
	name := "test_" + strings.ToLower(rand.Text())
	quoted := pgx.Identifier{name}.Sanitize()
	asAdmin(t, url, func(ctx context.Context, conn *pgx.Conn) error {
		if err := createRoles(ctx, conn); err != nil {
			return err
		}
		_, err := conn.Exec(ctx, "create schema "+quoted+" authorization "+string(RoleOwner))
		return err
	})
	t.Cleanup(func() {
		asAdmin(t, url, func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "drop schema "+quoted+" cascade")
			return err
		})
	})
	return &Schema{Name: name}
}

// Migrate applies the binary's migrations as RoleOwner.
func (s *Schema) Migrate(t *testing.T) {
	t.Helper()
	migrator, err := store.Default()
	if err == nil {
		_, err = migrator.Migrate(t.Context(), s.Pool(t, RoleOwner))
	}
	if err != nil {
		t.Fatalf("migrate %s: %v", s.Name, err)
	}
}

// Pool connects to the schema as role. It sets no statement timeout of its own.
func (s *Schema) Pool(t *testing.T, role Role) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(URL(t))
	if err != nil {
		t.Fatalf("parse %s: %v", URLEnv, err)
	}
	cfg.ConnConfig.User, cfg.ConnConfig.Password = string(role), password
	// Sent at connection start, so every pooled connection has them.
	cfg.ConnConfig.RuntimeParams["search_path"] = s.Name
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "20s"
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("open %s as %s: %v", s.Name, role, err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func asAdmin(t *testing.T, url string, fn func(context.Context, *pgx.Conn) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect to the test database: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if err := fn(ctx, conn); err != nil {
		t.Fatalf("test database setup: %v", err)
	}
}

// createRoles runs the shipped roles.sql, so tests exercise the real profile.
// Roles belong to the whole server and test packages run in parallel, hence the
// lock.
func createRoles(ctx context.Context, conn *pgx.Conn) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		statements := []string{"select pg_advisory_xact_lock(7461)", store.RolesSQL()}
		for _, role := range []Role{RoleOwner, RoleApp, RoleReadOnly} {
			statements = append(statements, "alter role "+string(role)+" password '"+password+"'")
		}
		for _, statement := range statements {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
}
