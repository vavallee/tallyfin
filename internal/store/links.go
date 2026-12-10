package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Links reads which Jellyfin users an account is linked to.
type Links struct{ pool *pgxpool.Pool }

// NewLinks returns the links of the accounts in pool.
func NewLinks(pool *pgxpool.Pool) *Links { return &Links{pool: pool} }

// Linked returns the Jellyfin ids of the users linked to the account, by server
// id. An account with no link gets an empty map.
func (l *Links) Linked(ctx context.Context, accountID int64) (map[int64]map[string]bool, error) {
	rows, err := l.pool.Query(ctx, `select u.server_id, u.jellyfin_user_id
		from account_jellyfin_user a join jellyfin_user u on u.id = a.user_id
		where a.account_id = $1 and u.deleted_at is null`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	linked := map[int64]map[string]bool{}
	for rows.Next() {
		var server int64
		var user string
		if err := rows.Scan(&server, &user); err != nil {
			return nil, err
		}
		if linked[server] == nil {
			linked[server] = map[string]bool{}
		}
		linked[server][user] = true
	}
	return linked, rows.Err()
}

// Played reports whether a Jellyfin user linked to the account has played the
// item.
func (l *Links) Played(ctx context.Context, accountID, serverID int64, item string) (bool, error) {
	var played bool
	err := l.pool.QueryRow(ctx, `select exists (
		select 1 from play p
		join account_jellyfin_user a on a.user_id = p.user_id
		where a.account_id = $1 and p.server_id = $2 and p.jellyfin_item_id = $3)`,
		accountID, serverID, item).Scan(&played)
	return played, err
}

// Label is how a Jellyfin user is shown: the friendly name given to it, if any,
// and whether it is archived. An unknown user has neither.
func (l *Links) Label(ctx context.Context, serverID int64, user string) (friendly string, archived bool, err error) {
	err = l.pool.QueryRow(ctx, `select coalesce(friendly_name, ''), archived_at is not null from jellyfin_user
		where server_id = $1 and jellyfin_user_id = $2`, serverID, user).Scan(&friendly, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return friendly, archived, err
}
