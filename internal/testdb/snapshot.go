package testdb

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Snapshot returns every row of every table in the pool's schema, as text that
// is equal for two calls only when no row was added, changed or removed.
func Snapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	ctx := t.Context()
	rows, err := pool.Query(ctx, `select tablename::text from pg_tables where schemaname = current_schema() order by 1`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) == 0 {
		t.Fatalf("list tables: %d found, %v", len(tables), err)
	}
	var all strings.Builder
	for _, table := range tables {
		var content string
		query := "select coalesce(string_agg(r::text, e'\\n' order by r::text), '') from " + pgx.Identifier{table}.Sanitize() + " r"
		if err := pool.QueryRow(ctx, query).Scan(&content); err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		all.WriteString(table + ":\n" + content + "\n")
	}
	return all.String()
}
