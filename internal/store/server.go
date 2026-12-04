package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vavallee/tallyfin/internal/domain/netpolicy"
	"github.com/vavallee/tallyfin/internal/servers"
)

// Servers stores the Jellyfin servers.
type Servers struct{ pool *pgxpool.Pool }

var _ servers.Store = (*Servers)(nil)

// NewServers returns the store.
func NewServers(pool *pgxpool.Pool) *Servers { return &Servers{pool} }

const serverColumns = `s.id, s.upstream_id, s.name, s.jellyfin_system_id, s.server_name,
	coalesce(s.version, ''), u.base_url, coalesce(s.deep_link_url, ''), s.thresholds, s.network_subnets,
	s.plaintext_public, s.created_at`

func scanServer(row pgx.CollectableRow) (servers.Server, error) {
	var (
		s                   servers.Server
		thresholds, subnets []byte
	)
	err := row.Scan(&s.ID, &s.UpstreamID, &s.Name, &s.SystemID, &s.ServerName, &s.Version, &s.URL,
		&s.DeepLinkURL, &thresholds, &subnets, &s.PlaintextPublic, &s.Created)
	if err != nil {
		return servers.Server{}, err
	}
	s.Created = s.Created.UTC()
	return s, errors.Join(json.Unmarshal(thresholds, &s.Thresholds), json.Unmarshal(subnets, &s.LocalSubnets))
}

func snapshots(s servers.Server) (thresholds, subnets string, err error) {
	t, errT := json.Marshal(s.Thresholds)
	n, errN := json.Marshal(append([]string{}, s.LocalSubnets...))
	return string(t), string(n), errors.Join(errT, errN)
}

// serverError names what a constraint refused.
func serverError(err error) error {
	var refused *pgconn.PgError
	if errors.As(err, &refused) {
		switch {
		case refused.ConstraintName == "server_jellyfin_system_id_key":
			return servers.ErrExists
		case refused.Code == "23503": // foreign_key_violation
			return servers.ErrHasHistory
		}
	}
	return err
}

// Add implements servers.Store. A zero deepLink is none.
func (s *Servers) Add(ctx context.Context, server servers.Server, deepLink netpolicy.URL) (int64, error) {
	thresholds, subnets, err := snapshots(server)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.pool.QueryRow(ctx, `insert into server (upstream_id, name, jellyfin_system_id, server_name,
			version, deep_link_url, thresholds, network_subnets, plaintext_public)
		values ($1, $2, $3, $4, $5, nullif($6, ''), $7, $8, $9) returning id`,
		server.UpstreamID, server.Name, server.SystemID, server.ServerName, server.Version, deepLink.String(),
		thresholds, subnets, server.PlaintextPublic).Scan(&id)
	return id, serverError(err)
}

// Update implements servers.Store: it writes everything that can change, and
// removes the upstream the server leaves.
func (s *Servers) Update(ctx context.Context, server servers.Server, deepLink netpolicy.URL) error {
	thresholds, subnets, err := snapshots(server)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var old int64
		err := tx.QueryRow(ctx, `select upstream_id from server where id = $1 for update`, server.ID).Scan(&old)
		if errors.Is(err, pgx.ErrNoRows) {
			return servers.ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update server set upstream_id = $2, name = $3, server_name = $4, version = $5,
				deep_link_url = nullif($6, ''), thresholds = $7, network_subnets = $8, plaintext_public = $9,
				updated_at = now() where id = $1`,
			server.ID, server.UpstreamID, server.Name, server.ServerName, server.Version, deepLink.String(),
			thresholds, subnets, server.PlaintextPublic)
		if err != nil || old == server.UpstreamID {
			return serverError(err)
		}
		return deleteUpstream(ctx, tx, old)
	})
}

// List implements servers.Store.
func (s *Servers) List(ctx context.Context) ([]servers.Server, error) {
	rows, err := s.pool.Query(ctx, `select `+serverColumns+`
		from server s join upstream u on u.id = s.upstream_id order by s.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanServer)
}

// Get implements servers.Store.
func (s *Servers) Get(ctx context.Context, id int64) (servers.Server, error) {
	rows, err := s.pool.Query(ctx, `select `+serverColumns+`
		from server s join upstream u on u.id = s.upstream_id where s.id = $1`, id)
	if err != nil {
		return servers.Server{}, err
	}
	found, err := pgx.CollectExactlyOneRow(rows, scanServer)
	if errors.Is(err, pgx.ErrNoRows) {
		return servers.Server{}, servers.ErrNotFound
	}
	return found, err
}

// Delete implements servers.Store: the server, its upstream and credential.
func (s *Servers) Delete(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var upstreamID int64
		err := tx.QueryRow(ctx, `delete from server where id = $1 returning upstream_id`, id).Scan(&upstreamID)
		if errors.Is(err, pgx.ErrNoRows) {
			return servers.ErrNotFound
		}
		if err != nil {
			return serverError(err)
		}
		return deleteUpstream(ctx, tx, upstreamID)
	})
}

// InstallID is what this install calls itself to a Jellyfin server.
func InstallID(ctx context.Context, pool *pgxpool.Pool) (string, error) {
	var id string
	err := pool.QueryRow(ctx, `select id::text from installation`).Scan(&id)
	return id, err
}
