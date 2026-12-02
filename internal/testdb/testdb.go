// Package testdb gives each test its own PostgreSQL schema.
package testdb

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Role string

const (
	RoleOwner    Role = "tallyfin_owner"
	RoleApp      Role = "tallyfin_app"
	RoleReadOnly Role = "tallyfin_ro"
)

type Schema struct{ Name string }

func URL(t *testing.T) string                       { t.Helper(); t.Fatal("not implemented"); return "" }
func NewSchema(t *testing.T) *Schema                { t.Helper(); t.Fatal("not implemented"); return nil }
func New(t *testing.T) *pgxpool.Pool                { t.Helper(); t.Fatal("not implemented"); return nil }
func (*Schema) Migrate(t *testing.T)                { t.Helper() }
func (*Schema) Pool(*testing.T, Role) *pgxpool.Pool { return nil }
