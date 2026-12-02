// Command tallyfin is the Tallyfin server. Until the service exists it prints
// which build it is, and manages the database schema:
//
//	tallyfin           print the version
//	tallyfin migrate   apply pending migrations
//	tallyfin db-check  compare the database with this binary, changing nothing
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/config"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/version"
)

var errUsage = errors.New("usage: tallyfin [migrate | db-check]")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.LookupEnv, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tallyfin:", err)
		os.Exit(1)
	}
}

type databaseCommand func(context.Context, *store.Migrator, *pgxpool.Pool, io.Writer) error

func run(ctx context.Context, args []string, env config.LookupFunc, out io.Writer) error {
	if len(args) == 0 {
		_, err := fmt.Fprintln(out, version.Current())
		return err
	}
	command := map[string]databaseCommand{"migrate": migrate, "db-check": dbCheck}[args[0]]
	if command == nil || len(args) > 1 {
		return errUsage
	}
	return withDatabase(ctx, env, out, command)
}

func withDatabase(ctx context.Context, env config.LookupFunc, out io.Writer, command databaseCommand) error {
	url, err := config.DatabaseURL(env)
	if err != nil {
		return err
	}
	migrator, err := store.Default()
	if err != nil {
		return err
	}
	pool, err := store.Open(ctx, string(url.Reveal()))
	if err != nil {
		return err
	}
	defer pool.Close()
	return command(ctx, migrator, pool, out)
}

func migrate(ctx context.Context, migrator *store.Migrator, pool *pgxpool.Pool, out io.Writer) error {
	applied, err := migrator.Migrate(ctx, pool)
	for _, name := range applied {
		if _, writeErr := fmt.Fprintln(out, "applied", name); writeErr != nil {
			return errors.Join(err, writeErr)
		}
	}
	if err == nil && len(applied) == 0 {
		_, err = fmt.Fprintln(out, "nothing to apply")
	}
	return err
}

func dbCheck(ctx context.Context, migrator *store.Migrator, pool *pgxpool.Pool, out io.Writer) error {
	report, err := migrator.Check(ctx, pool)
	if err != nil {
		return err
	}
	for _, line := range []struct {
		label string
		names []string
	}{
		{"applied", report.Applied},
		{"pending", report.Pending},
		{"unknown to this binary", report.Foreign},
		{"changed", report.Changed},
		{"out of order", report.OutOfOrder},
	} {
		if len(line.names) == 0 {
			continue
		}
		if _, err := fmt.Fprintf(out, "%s: %s\n", line.label, strings.Join(line.names, ", ")); err != nil {
			return err
		}
	}
	return report.Err()
}

func describe(err error) string { return err.Error() }
