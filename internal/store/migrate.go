package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var embedded embed.FS

//go:embed sql/grants.sql
var grantsSQL string

// Reasons the runner refuses a set of files or a database (B36).
var (
	ErrBadName          = errors.New("migration file name is not NNN_description.sql")
	ErrDuplicateNumber  = errors.New("two migrations have the same number")
	ErrOutOfOrder       = errors.New("migration is numbered below one already applied")
	ErrChecksumMismatch = errors.New("applied migration differs from the embedded file")
	ErrDatabaseAhead    = errors.New("database has migrations this binary does not")
	ErrPending          = errors.New("database has pending migrations")
)

// lockKey is the advisory lock every runner takes, so that only one migrates a
// database at a time. It must never change: two versions of tallyfin have to
// exclude each other during an upgrade.
const lockKey int64 = 0x74616c6c7966696e // "tallyfin"

var fileName = regexp.MustCompile(`^(\d{3})_[a-z0-9_]+\.sql$`)

type migration struct {
	version  int
	name     string
	body     string
	checksum string
}

// Migrator applies numbered SQL files and records each in schema_migrations.
type Migrator struct {
	migrations []migration // ascending by version
	grants     string      // run after every Migrate; may be empty
}

// Default returns the Migrator for the migrations built into this binary.
func Default() (*Migrator, error) {
	files, err := fs.Sub(embedded, "migrations")
	if err != nil {
		return nil, err
	}
	m, err := NewMigrator(files)
	if err != nil {
		return nil, err
	}
	m.grants = grantsSQL
	return m, nil
}

// NewMigrator reads every file at the root of files as a migration.
func NewMigrator(files fs.FS) (*Migrator, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	m := &Migrator{}
	for _, entry := range entries {
		next, err := readMigration(files, entry.Name())
		if err != nil {
			return nil, err
		}
		m.migrations = append(m.migrations, next)
	}
	return m, m.sort()
}

func readMigration(files fs.FS, name string) (migration, error) {
	match := fileName.FindStringSubmatch(name)
	if match == nil {
		return migration{}, fmt.Errorf("%w: %s", ErrBadName, name)
	}
	version, err := strconv.Atoi(match[1])
	if err != nil || version == 0 {
		return migration{}, fmt.Errorf("%w: %s", ErrBadName, name)
	}
	body, err := fs.ReadFile(files, name)
	if err != nil {
		return migration{}, err
	}
	sum := sha256.Sum256(body)
	return migration{version, name, string(body), hex.EncodeToString(sum[:])}, nil
}

func (m *Migrator) sort() error {
	slices.SortFunc(m.migrations, func(a, b migration) int { return a.version - b.version })
	for i := 1; i < len(m.migrations); i++ {
		if prev, next := m.migrations[i-1], m.migrations[i]; prev.version == next.version {
			return fmt.Errorf("%w: %s and %s", ErrDuplicateNumber, prev.name, next.name)
		}
	}
	return nil
}

// Report compares a database's ledger with the binary's migrations. Each list
// holds file names.
type Report struct {
	Applied    []string // recorded and identical
	Pending    []string // not yet applied
	Foreign    []string // recorded, unknown to this binary
	Changed    []string // recorded under another name or checksum
	OutOfOrder []string // pending, but numbered below an applied one
}

// Err returns nil when the database matches the binary, and otherwise the most
// serious difference.
func (r Report) Err() error {
	for _, problem := range []struct {
		names []string
		err   error
	}{
		{r.Foreign, ErrDatabaseAhead},
		{r.Changed, ErrChecksumMismatch},
		{r.OutOfOrder, ErrOutOfOrder},
		{r.Pending, ErrPending},
	} {
		if len(problem.names) > 0 {
			return fmt.Errorf("%w: %s", problem.err, strings.Join(problem.names, ", "))
		}
	}
	return nil
}

// querier is the read access Check needs; a pool and a connection both have it.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

type ledgerRow struct {
	Version  int
	Name     string
	Checksum string
}

// Check reports the state of the current schema without changing it.
func (m *Migrator) Check(ctx context.Context, pool *pgxpool.Pool) (Report, error) {
	return m.check(ctx, pool)
}

func (m *Migrator) check(ctx context.Context, db querier) (Report, error) {
	rows, err := readLedger(ctx, db)
	if err != nil {
		return Report{}, fmt.Errorf("read the migration ledger: %w", err)
	}
	return m.compare(rows), nil
}

// readLedger returns no rows when the current schema has no ledger yet.
func readLedger(ctx context.Context, db querier) ([]ledgerRow, error) {
	found, err := db.Query(ctx, `select true from information_schema.tables
		where table_schema = current_schema() and table_name = 'schema_migrations'`)
	if err != nil {
		return nil, err
	}
	exists, err := pgx.CollectRows(found, pgx.RowTo[bool])
	if err != nil || len(exists) == 0 {
		return nil, err
	}
	rows, err := db.Query(ctx, `select version, name, checksum from schema_migrations order by version`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ledgerRow])
}

func (m *Migrator) compare(ledger []ledgerRow) Report {
	var report Report
	recorded := make(map[int]ledgerRow, len(ledger))
	highest := 0
	for _, row := range ledger {
		recorded[row.Version] = row
		highest = max(highest, row.Version)
	}
	for _, next := range m.migrations {
		row, applied := recorded[next.version]
		delete(recorded, next.version)
		switch {
		case !applied && next.version < highest:
			report.OutOfOrder = append(report.OutOfOrder, next.name)
		case !applied:
			report.Pending = append(report.Pending, next.name)
		case row.Name != next.name || row.Checksum != next.checksum:
			report.Changed = append(report.Changed, next.name)
		default:
			report.Applied = append(report.Applied, next.name)
		}
	}
	for _, row := range ledger {
		if _, unknown := recorded[row.Version]; unknown {
			report.Foreign = append(report.Foreign, row.Name)
		}
	}
	return report
}

// Migrate applies the pending migrations, each in one transaction with its
// ledger row, and returns their names. It changes nothing if the database is
// ahead of the binary, an applied file has changed, or a file is out of order.
func (m *Migrator) Migrate(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	conn, err := lockedConn(ctx, pool)
	if err != nil {
		return nil, err
	}
	// Closing the connection releases the lock and discards its settings.
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	report, err := m.check(ctx, conn)
	if err != nil {
		return nil, err
	}
	if err := report.Err(); err != nil && !errors.Is(err, ErrPending) {
		return nil, err
	}
	applied, err := m.apply(ctx, conn, report.Pending)
	if err != nil {
		return applied, err
	}
	return applied, m.applyGrants(ctx, conn)
}

// lockedConn takes a connection out of the pool and holds the migration lock on
// it, with the ledger created.
func lockedConn(ctx context.Context, pool *pgxpool.Pool) (*pgx.Conn, error) {
	pooled, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	conn := pooled.Hijack()
	for _, statement := range []string{
		// Waiting for another runner, and DDL on a large table, both outlast
		// the application's statement timeout.
		`set statement_timeout = 0`,
		fmt.Sprintf(`select pg_advisory_lock(%d)`, lockKey),
		`create table if not exists schema_migrations (
			version    integer primary key,
			name       text not null,
			checksum   text not null,
			applied_at timestamptz not null default now())`,
	} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return nil, errors.Join(fmt.Errorf("prepare migration: %w", err), conn.Close(ctx))
		}
	}
	return conn, nil
}

func (m *Migrator) apply(ctx context.Context, conn *pgx.Conn, pending []string) ([]string, error) {
	var applied []string
	for _, next := range m.migrations {
		if !slices.Contains(pending, next.name) {
			continue
		}
		if err := applyOne(ctx, conn, next); err != nil {
			return applied, fmt.Errorf("%s: %w", next.name, err)
		}
		applied = append(applied, next.name)
	}
	return applied, nil
}

func applyOne(ctx context.Context, conn *pgx.Conn, next migration) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		// Fail rather than queue every later query behind a table lock.
		if _, err := tx.Exec(ctx, `set local lock_timeout = '5s'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, next.body); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into schema_migrations (version, name, checksum) values ($1, $2, $3)`,
			next.version, next.name, next.checksum)
		return err
	})
}

// applyGrants runs on every Migrate, so a missing or extra privilege is
// corrected even when there is nothing to apply.
func (m *Migrator) applyGrants(ctx context.Context, conn *pgx.Conn) error {
	if m.grants == "" {
		return nil
	}
	if _, err := conn.Exec(ctx, m.grants); err != nil {
		return fmt.Errorf("apply role grants: %w", err)
	}
	return nil
}
