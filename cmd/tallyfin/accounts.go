package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/auth"
	"github.com/vavallee/tallyfin/internal/crypto/mac"
	"github.com/vavallee/tallyfin/internal/store"
)

func newAudit(pool *pgxpool.Pool, logger *slog.Logger, storeAddresses bool) *audit.Recorder {
	events := store.NewAudit(pool)
	if !storeAddresses {
		events = events.WithoutAddresses()
	}
	return audit.NewRecorder(events, logger, nil)
}

func newAuth(accounts *store.Accounts, keys *mac.Ring, tokens bool, recorder *audit.Recorder) *auth.Service {
	return auth.New(auth.Config{
		Store: accounts, Keys: keys, Hasher: auth.NewHasher(auth.DefaultParams),
		TokensDisabled: !tokens, Audit: recorder,
	})
}

// resetPassword is the way back in for a locked-out account. The password
// comes from standard input, so it is in no argument list or shell history.
func resetPassword(username string, in io.Reader) (databaseCommand, error) {
	password, err := readLine(in)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, _ *store.Migrator, pool *pgxpool.Pool, out io.Writer) error {
		ended, err := newAuth(store.NewAccounts(pool), nil, false, newAudit(pool, nil, true)).ResetPassword(ctx, username, password) // needs no keys
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "password reset; %d sessions ended, %d tokens revoked\n", ended.Revoked, ended.Tokens)
		return err
	}, nil
}

// readLine reads the first line, keeping any spaces: they are part of it.
func readLine(in io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(in, auth.MaxPasswordBytes+2)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read the password: %w", err)
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("give the new password on standard input")
	}
	return line, nil
}
