package testdb_test

import (
	"testing"

	"github.com/vavallee/tallyfin/internal/testdb"
)

func TestSnapshot_SeesInsertUpdateAndDelete(t *testing.T) {
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	pool := schema.Pool(t, testdb.RoleOwner)
	exec := func(statement string) string {
		t.Helper()
		if _, err := pool.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
		return testdb.Snapshot(t, pool)
	}
	empty := testdb.Snapshot(t, pool)

	inserted := exec(`insert into person (display_name) values ('a')`)
	updated := exec(`update person set display_name = 'b'`)
	unchanged := testdb.Snapshot(t, pool)
	deleted := exec(`delete from person`)

	if empty == "" || inserted == empty || updated == inserted || unchanged != updated || deleted != empty {
		t.Errorf("empty %q\ninserted %q\nupdated %q\nunchanged %q\ndeleted %q", empty, inserted, updated, unchanged, deleted)
	}
}
