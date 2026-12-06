package store

import (
	"context"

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
