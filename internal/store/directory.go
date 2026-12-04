package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/jellyfin"
	"github.com/vavallee/tallyfin/internal/serversync"
)

// Directory stores the users and libraries of the servers.
type Directory struct{ pool *pgxpool.Pool }

var _ serversync.Store = (*Directory)(nil)

// NewDirectory returns the store.
func NewDirectory(pool *pgxpool.Pool) *Directory { return &Directory{pool} }

// SaveUsers implements serversync.Store.
func (d *Directory) SaveUsers(ctx context.Context, serverID int64, users []jellyfin.User) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		listed := make([]string, len(users))
		for i, u := range users {
			listed[i] = u.ID
			if _, err := tx.Exec(ctx, `insert into jellyfin_user
					(server_id, jellyfin_user_id, name, avatar_tag, is_admin, disabled)
				values ($1, $2, $3, nullif($4, ''), $5, $6)
				on conflict (server_id, jellyfin_user_id) do update set
					name = excluded.name, avatar_tag = excluded.avatar_tag, is_admin = excluded.is_admin,
					disabled = excluded.disabled, deleted_at = null`,
				serverID, u.ID, u.Name, u.PrimaryImageTag, u.Policy.IsAdministrator, u.Policy.IsDisabled); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `update jellyfin_user set deleted_at = now()
			where server_id = $1 and deleted_at is null and jellyfin_user_id <> all($2)`, serverID, listed)
		return err
	})
}

// SaveLibraries implements serversync.Store.
func (d *Directory) SaveLibraries(ctx context.Context, serverID int64, libraries []jellyfin.Library) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		listed := make([]string, len(libraries))
		for i, l := range libraries {
			listed[i] = l.ItemID
			if _, err := tx.Exec(ctx, `insert into library (server_id, jellyfin_item_id, name, collection_type)
				values ($1, $2, $3, nullif($4, ''))
				on conflict (server_id, jellyfin_item_id) do update set
					name = excluded.name, collection_type = excluded.collection_type, deleted_at = null`,
				serverID, l.ItemID, l.Name, l.CollectionType); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `update library set deleted_at = now()
			where server_id = $1 and deleted_at is null and jellyfin_item_id <> all($2)`, serverID, listed)
		return err
	})
}

// UserExcluded implements serversync.Store.
func (d *Directory) UserExcluded(ctx context.Context, serverID int64, jellyfinUserID string) (bool, error) {
	var excluded bool
	err := d.pool.QueryRow(ctx, `select exists (select 1 from jellyfin_user
		where server_id = $1 and jellyfin_user_id = $2 and (excluded or not keep_history))`,
		serverID, jellyfinUserID).Scan(&excluded)
	return excluded, err
}

// ExcludedLibraries implements serversync.Store.
func (d *Directory) ExcludedLibraries(ctx context.Context, serverID int64) ([]string, error) {
	rows, err := d.pool.Query(ctx, `select jellyfin_item_id from library
		where server_id = $1 and (excluded or not keep_history)`, serverID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
