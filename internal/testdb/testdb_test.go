package testdb_test

import (
	"testing"

	"github.com/vavallee/tallyfin/internal/testdb"
)

func currentUser(t *testing.T, schema *testdb.Schema, role testdb.Role) (user, current string) {
	t.Helper()
	err := schema.Pool(t, role).QueryRow(t.Context(), `select current_user, coalesce(current_schema(), '')`).Scan(&user, &current)
	if err != nil {
		t.Fatal(err)
	}
	return user, current
}

func TestTestDB_NoCallerGetsOwnerRole(t *testing.T) {
	var user string
	var ownsTables bool
	err := testdb.New(t).QueryRow(t.Context(),
		`select current_user, exists(select 1 from pg_tables
		 where schemaname = current_schema() and tableowner = current_user)`).Scan(&user, &ownsTables)

	if err != nil {
		t.Fatal(err)
	}
	if user != string(testdb.RoleApp) || ownsTables {
		t.Errorf("New connects as %s (owns tables: %v), want the app role", user, ownsTables)
	}
}

func TestTestDB_RoleIsTheOneAskedFor(t *testing.T) {
	schema := testdb.NewSchema(t)

	for _, role := range []testdb.Role{testdb.RoleOwner, testdb.RoleApp, testdb.RoleReadOnly} {
		user, current := currentUser(t, schema, role)
		if user != string(role) {
			t.Errorf("Pool(%s) connects as %s", role, user)
		}
		// current_schema is null without USAGE, which only a migrated schema grants.
		if role == testdb.RoleOwner && current != schema.Name {
			t.Errorf("owner search_path resolves to %q, want %q", current, schema.Name)
		}
	}
}

func TestTestDB_EachSchemaIsSeparate(t *testing.T) {
	first, second := testdb.NewSchema(t), testdb.NewSchema(t)

	if first.Name == second.Name {
		t.Error("two calls share a schema")
	}
}
