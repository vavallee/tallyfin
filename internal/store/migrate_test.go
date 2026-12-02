package store_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

// files builds a migration set from name, body pairs.
func files(pairs ...string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for pair := range slices.Chunk(pairs, 2) {
		fsys[pair[0]] = &fstest.MapFile{Data: []byte(pair[1])}
	}
	return fsys
}

func migrator(t *testing.T, fsys fstest.MapFS) *store.Migrator {
	t.Helper()
	m, err := store.NewMigrator(fsys)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	return m
}

func emptyDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return testdb.NewSchema(t).Pool(t, testdb.RoleOwner)
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var exists bool
	err := pool.QueryRow(t.Context(),
		`select exists(select 1 from information_schema.tables
		 where table_schema = current_schema() and table_name = $1)`, name).Scan(&exists)
	if err != nil {
		t.Fatal(err)
	}
	return exists
}

func ledger(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `select name from schema_migrations order by version`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

func migrate(t *testing.T, pool *pgxpool.Pool, fsys fstest.MapFS) []string {
	t.Helper()
	applied, err := migrator(t, fsys).Migrate(t.Context(), pool)
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return applied
}

const (
	first  = "create table first_table (id int);"
	second = "create table second_table (id int);"
	third  = "create table third_table (id int);"
)

func TestMigrate_AppliesPendingInOrderOnce(t *testing.T) {
	pool := emptyDB(t)
	fsys := files("002_second.sql", second, "001_first.sql", first)

	applied := migrate(t, pool, fsys)
	again := migrate(t, pool, fsys)

	want := []string{"001_first.sql", "002_second.sql"}
	if !slices.Equal(applied, want) || len(again) != 0 {
		t.Errorf("applied %v then %v, want %v then nothing", applied, again, want)
	}
	if got := ledger(t, pool); !slices.Equal(got, want) {
		t.Errorf("ledger = %v, want %v", got, want)
	}
}

func TestMigrate_AppliesEachMigrationInOneTransactionWithItsLedgerRow(t *testing.T) {
	pool := emptyDB(t)
	broken := "create table half_done (id int); select 1/0;"

	_, err := migrator(t, files("001_first.sql", first, "002_broken.sql", broken)).Migrate(t.Context(), pool)

	if err == nil || !strings.Contains(err.Error(), "002_broken.sql") {
		t.Fatalf("err = %v, want one naming 002_broken.sql", err)
	}
	if tableExists(t, pool, "half_done") {
		t.Error("the failed migration left half_done behind")
	}
	if got := ledger(t, pool); !slices.Equal(got, []string{"001_first.sql"}) {
		t.Errorf("ledger = %v, want only 001_first.sql", got)
	}
}

func TestMigrate_LedgerFailureRollsBackTheSchemaChange(t *testing.T) {
	pool := emptyDB(t)
	// The migration itself succeeds and then makes its own ledger insert fail.
	poison := "create table poisoned (id int); alter table schema_migrations add constraint no_more check (version < 2);"

	_, err := migrator(t, files("001_first.sql", first, "002_poison.sql", poison)).Migrate(t.Context(), pool)

	if err == nil {
		t.Fatal("Migrate succeeded")
	}
	if tableExists(t, pool, "poisoned") {
		t.Error("schema change committed without its ledger row")
	}
}

func TestMigrate_RefusesDuplicateNumber(t *testing.T) {
	_, err := store.NewMigrator(files("001_first.sql", first, "001_other.sql", second))

	if !errors.Is(err, store.ErrDuplicateNumber) {
		t.Errorf("err = %v, want ErrDuplicateNumber", err)
	}
}

func TestMigrate_RefusesBadFileName(t *testing.T) {
	for _, name := range []string{"first.sql", "1_first.sql", "001-first.sql", "000_zero.sql"} {
		if _, err := store.NewMigrator(files(name, first)); !errors.Is(err, store.ErrBadName) {
			t.Errorf("%s: err = %v, want ErrBadName", name, err)
		}
	}
}

// refuses runs before, then expects after to be refused with want and to
// change nothing.
func refuses(t *testing.T, before, after fstest.MapFS, want error) {
	t.Helper()
	pool := emptyDB(t)
	migrate(t, pool, before)
	recorded := ledger(t, pool)

	_, err := migrator(t, after).Migrate(t.Context(), pool)

	if !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
	if got := ledger(t, pool); !slices.Equal(got, recorded) {
		t.Errorf("refused run changed the ledger: %v -> %v", recorded, got)
	}
	if tableExists(t, pool, "third_table") {
		t.Error("refused run applied a pending migration")
	}
}

func TestMigrate_RefusesOutOfOrder(t *testing.T) {
	refuses(t,
		files("001_first.sql", first, "004_second.sql", second),
		files("001_first.sql", first, "002_third.sql", third, "004_second.sql", second),
		store.ErrOutOfOrder)
}

func TestMigrate_RefusesChecksumMismatch(t *testing.T) {
	refuses(t,
		files("001_first.sql", first),
		files("001_first.sql", first+" -- edited", "002_third.sql", third),
		store.ErrChecksumMismatch)
}

func TestMigrate_RefusesRenamedMigration(t *testing.T) {
	refuses(t,
		files("001_first.sql", first),
		files("001_renamed.sql", first, "002_third.sql", third),
		store.ErrChecksumMismatch)
}

func TestMigrate_RefusesDatabaseAheadOfBinary(t *testing.T) {
	refuses(t,
		files("001_first.sql", first, "002_second.sql", second),
		files("001_first.sql", first),
		store.ErrDatabaseAhead)
}

func TestMigrate_ConcurrentRunnersApplyOnce(t *testing.T) {
	pool := emptyDB(t)
	m := migrator(t, files("001_first.sql", "select pg_sleep(0.2); "+first, "002_second.sql", second))
	errs := make([]error, 4)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = m.Migrate(context.Background(), pool)
		})
	}
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatalf("concurrent Migrate: %v", err)
	}
	if got := ledger(t, pool); len(got) != 2 {
		t.Errorf("ledger = %v", got)
	}
}

func TestDBCheck_OfflineReportsPendingAndForeignMigrations(t *testing.T) {
	pool := emptyDB(t)
	migrate(t, pool, files("001_first.sql", first, "003_newer.sql", second))

	report, err := migrator(t, files("001_first.sql", first, "004_third.sql", third)).Check(t.Context(), pool)

	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !slices.Equal(report.Pending, []string{"004_third.sql"}) {
		t.Errorf("Pending = %v", report.Pending)
	}
	if !slices.Equal(report.Foreign, []string{"003_newer.sql"}) {
		t.Errorf("Foreign = %v", report.Foreign)
	}
	if !errors.Is(report.Err(), store.ErrDatabaseAhead) {
		t.Errorf("Err() = %v, want ErrDatabaseAhead", report.Err())
	}
	if tableExists(t, pool, "third_table") {
		t.Error("Check applied a migration")
	}
}

func TestDBCheck_EmptyDatabaseIsPendingAndStaysEmpty(t *testing.T) {
	pool := emptyDB(t)

	report, err := migrator(t, files("001_first.sql", first)).Check(t.Context(), pool)

	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !errors.Is(report.Err(), store.ErrPending) {
		t.Errorf("Err() = %v, want ErrPending", report.Err())
	}
	if tableExists(t, pool, "schema_migrations") {
		t.Error("Check created the ledger")
	}
}

func TestDBCheck_UpToDateHasNoError(t *testing.T) {
	pool := emptyDB(t)
	fsys := files("001_first.sql", first)
	migrate(t, pool, fsys)

	report, err := migrator(t, fsys).Check(t.Context(), pool)

	if err != nil || report.Err() != nil || len(report.Applied) != 1 {
		t.Errorf("Check = %+v, %v", report, err)
	}
}

// Another schema in the same database has its own ledger; it must not count.
func TestDBCheck_ReadsOnlyTheCurrentSchema(t *testing.T) {
	fsys := files("001_first.sql", first)
	migrate(t, emptyDB(t), fsys)

	report, err := migrator(t, fsys).Check(t.Context(), emptyDB(t))

	if err != nil || len(report.Pending) != 1 {
		t.Errorf("Check = %+v, %v; want 001 pending", report, err)
	}
}
