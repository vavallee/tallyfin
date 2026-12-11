//go:build !race

// The race detector would find nothing here and double two minutes of writing
// rows; the run without it covers these.

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/stats"
	"github.com/vavallee/tallyfin/internal/history"
	"github.com/vavallee/tallyfin/internal/statistics"
	"github.com/vavallee/tallyfin/internal/store"
	"github.com/vavallee/tallyfin/internal/testdb"
)

const (
	// statementLimit is the timeout every connection of the service sets.
	statementLimit = 30 * time.Second
)

// synthetic writes a million plays over two years, of 200 users and 20000
// items in 10 libraries, each with its video stream.
func synthetic(t *testing.T) *store.History {
	t.Helper()
	schema := testdb.NewSchema(t)
	schema.Migrate(t)
	pool := schema.Pool(t, testdb.RoleOwner) // may analyse what it has written
	for _, statement := range []string{
		`insert into upstream (kind, base_url) values ('jellyfin', 'http://jellyfin.test')`,
		`insert into server (upstream_id, name, jellyfin_system_id) select id, 's', 'sys' from upstream`,
		`insert into jellyfin_user (server_id, jellyfin_user_id, name)
			select s.id, 'u' || n, 'user ' || n from server s, generate_series(0, 199) n`,
		`insert into library (server_id, jellyfin_item_id, name)
			select s.id, 'l' || n, 'library ' || n from server s, generate_series(0, 9) n`,
		`insert into media_item (server_id, library_id, jellyfin_item_id, kind, name, series_item_id, date_created)
			select l.server_id, l.id, 'i' || n, 'Episode', 'item ' || n, 'series' || (n % 500),
				timestamptz '2025-01-01' + make_interval(mins => n)
			from generate_series(0, 19999) n join library l on l.jellyfin_item_id = 'l' || (n % 10)`,
		`insert into play (id, server_id, user_id, media_item_id, jellyfin_item_id, title, title_snapshot, class,
				client, device_name, started_at, stopped_at, last_observed_at, play_ms, watched, source, state,
				group_id, initial_play_method)
			select gen_random_uuid(), m.server_id, u.id, m.id, m.jellyfin_item_id, m.name,
				'{"seriesName":"a series"}', (array['movie','episode','track'])[1 + n % 3], 'client ' || (n % 12),
				'device ' || (n % 40), at, at + interval '20 minutes', at, 1200000, n % 2 = 0, 'live', 'closed',
				null, (array['DirectPlay','DirectStream','Transcode'])[1 + n % 3]
			from generate_series(1, 1000000) n
				cross join lateral (select timestamptz '2025-01-01' + make_interval(secs => n * 63) as at) w
				join media_item m on m.jellyfin_item_id = 'i' || (n * 7 % 20000)
				join jellyfin_user u on u.jellyfin_user_id = 'u' || (n * 13 % 200)`,
		`insert into play_stream (play_id, kind, segment, valid_from, source, decision, delivered)
			select id, 'video', 1, started_at, '{"width":1920,"height":1080}',
				case initial_play_method when 'Transcode' then 'transcode' else 'direct_play' end, '{}' from play`,
		`analyze`,
	} {
		if _, err := pool.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	return store.NewHistory(schema.Pool(t, testdb.RoleApp))
}

// Every statistics query over all of a million plays finishes inside the
// statement timeout.
func TestStatisticsQueries_FinishOnAMillionPlays(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a million plays")
	}
	h := synthetic(t)
	q := history.Query{Counted: history.CountedOnly, Grouping: true}
	from, until := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	type query struct {
		name string
		run  func(context.Context) error
	}
	queries := []query{
		{"last watched", func(ctx context.Context) error { _, err := h.LastWatched(ctx, q, 10); return err }},
		{"shelves", func(ctx context.Context) error { _, err := h.Shelves(ctx, q); return err }},
		{"recently added", func(ctx context.Context) error {
			_, err := h.RecentlyAdded(ctx, q, []string{"Episode"}, 50)
			return err
		}},
		{"concurrency", func(ctx context.Context) error {
			return h.Streams(ctx, q, from, until, until, func(stats.Interval) {})
		}},
		{"sizes", func(ctx context.Context) error { _, err := h.Sizes(ctx, q, true); return err }},
		{"totals", func(ctx context.Context) error {
			_, err := h.Totals(ctx, q, []time.Time{from, {}})
			return err
		}},
	}
	for _, by := range []statistics.Dimension{
		statistics.Movie, statistics.Show, statistics.Artist, statistics.Library, statistics.User,
		statistics.Client, statistics.Player,
	} {
		queries = append(queries, query{"ranked by " + string(by), func(ctx context.Context) error {
			_, err := h.Ranked(ctx, q, by, statistics.ByPlays, true, 10)
			return err
		}})
	}
	for _, by := range []statistics.Dimension{statistics.MediaType, statistics.Decision} {
		queries = append(queries, query{"series by " + string(by), func(ctx context.Context) error {
			_, err := h.Series(ctx, q, stats.Day, by, "Europe/London")
			return err
		}})
	}
	for _, query := range queries {
		ctx, cancel := context.WithTimeout(t.Context(), statementLimit)
		start := time.Now()
		err := query.run(ctx)
		cancel()
		t.Logf("%s: %v", query.name, time.Since(start).Round(10*time.Millisecond))
		if err != nil {
			t.Errorf("%s: %v", query.name, err)
		}
	}
}
