// Command tallyfin is the Tallyfin server.
//
//	tallyfin           print the version
//	tallyfin serve     run the service
//	tallyfin healthcheck  exit non-zero unless the running service is ready
//	tallyfin migrate   apply pending migrations
//	tallyfin db-check  compare the database with this binary, changing nothing
//	tallyfin rekey     re-encrypt stored secrets under the first keyring key;
//	                   run it with the service stopped
//	tallyfin reset-password NAME
//	                   set an account's password from standard input, enable
//	                   the account and end its sessions
package main

import (
	_ "time/tzdata" // the image has no zone files to rely on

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
	"github.com/vavallee/tallyfin/internal/crypto/secretbox"
	"github.com/vavallee/tallyfin/internal/redact"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/version"
)

var errUsage = errors.New("usage: tallyfin [serve | healthcheck | migrate | db-check | rekey | reset-password NAME]")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.LookupEnv, streams{os.Stdin, os.Stdout, os.Stderr})
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tallyfin:", describe(err))
		os.Exit(1)
	}
}

// streams are where a command reads and writes. console is for what a person
// at the terminal must see and no log may keep.
type streams struct {
	in           io.Reader
	out, console io.Writer
}

type databaseCommand func(context.Context, *store.Migrator, *pgxpool.Pool, io.Writer) error

func run(ctx context.Context, args []string, env config.LookupFunc, std streams) error {
	if len(args) == 0 {
		_, err := fmt.Fprintln(std.out, version.Current())
		return err
	}
	if args[0] == "reset-password" {
		return runResetPassword(ctx, args[1:], env, std)
	}
	if len(args) > 1 {
		return errUsage
	}
	switch args[0] {
	case "serve":
		return serve(ctx, env, std)
	case "healthcheck":
		return healthcheck(ctx, env)
	}
	command, err := commandFor(args[0], env)
	if err != nil {
		return err
	}
	return withDatabase(ctx, env, std.out, command)
}

func runResetPassword(ctx context.Context, args []string, env config.LookupFunc, std streams) error {
	if len(args) != 1 {
		return errUsage
	}
	command, err := resetPassword(args[0], std.in)
	if err != nil {
		return err
	}
	return withDatabase(ctx, env, std.out, command)
}

// commandFor reads what a command needs besides the database, so a mistake in
// it is reported before anything connects.
func commandFor(name string, env config.LookupFunc) (databaseCommand, error) {
	switch name {
	case "migrate":
		return migrate, nil
	case "db-check":
		return dbCheck, nil
	case "rekey":
		return rekey(env)
	}
	return nil, errUsage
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

func rekey(env config.LookupFunc) (databaseCommand, error) {
	ring, err := keyRing(env)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, _ *store.Migrator, pool *pgxpool.Pool, out io.Writer) error {
		result, err := store.Rekey(ctx, pool, ring)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "re-encrypted %d of %d credentials under key %s\n",
			result.Rewritten, result.Total, ring.ActiveID())
		return err
	}, nil
}

func keyRing(env config.LookupFunc) (*secretbox.Ring, error) {
	configured, err := config.LoadKeyring(env)
	if err != nil {
		return nil, err
	}
	return ringOf(configured)
}

// ringOf is the configured keyring as the encryption takes it.
func ringOf(configured config.Keyring) (*secretbox.Ring, error) {
	var keys []secretbox.Key
	for _, key := range configured.Keys() {
		keys = append(keys, secretbox.Key{ID: key.ID, Material: key.Material.Reveal()})
	}
	return secretbox.NewRing(keys...)
}

// describe is the text printed for a failed command.
func describe(err error) string { return redact.String(err.Error()) }
