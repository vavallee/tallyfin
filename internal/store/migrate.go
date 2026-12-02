package store

import (
	"context"
	"errors"
	"io/fs"

	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrDuplicateNumber  = errors.New("duplicate")
	ErrBadName          = errors.New("bad name")
	ErrOutOfOrder       = errors.New("order")
	ErrChecksumMismatch = errors.New("checksum")
	ErrDatabaseAhead    = errors.New("ahead")
	ErrPending          = errors.New("pending")
)

type Migrator struct{}

type Report struct{ Applied, Pending, Foreign []string }

func (Report) Err() error { return nil }

func NewMigrator(fs.FS) (*Migrator, error) { return &Migrator{}, nil }

func (*Migrator) Migrate(context.Context, *pgxpool.Pool) ([]string, error) { return nil, nil }

func (*Migrator) Check(context.Context, *pgxpool.Pool) (Report, error) { return Report{}, nil }

func Open(context.Context, string) (*pgxpool.Pool, error) { return nil, nil }
