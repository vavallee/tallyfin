// Command fakejellyfin runs the fake Jellyfin server for the end-to-end test,
// with an address where the test scripts what plays, and what has been played.
// It is not part of the product.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	jellyfinfake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

func main() {
	control := flag.String("control", "127.0.0.1:58200", "where the test controls the fake")
	database := flag.String("database", "", "the database of the tallyfin under test, for its history")
	flag.Parse()

	user := jellyfinfake.User{ID: fixture.ID(1), Name: "viewer one"}
	item := jellyfinfake.Item{ID: fixture.ID(100), Name: "An end-to-end film", Type: "Movie", Runtime: time.Hour}
	fake := jellyfinfake.New(jellyfinfake.Options{
		State: jellyfinfake.State{Users: []jellyfinfake.User{user}, Items: []jellyfinfake.Item{item}},
	})
	defer fake.Close()

	handle := func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /server": // the server to add in the setup wizard
			_, _ = fmt.Fprintf(w, `{"url":%q,"apiKey":%q}`, fake.URL(), jellyfinfake.APIKey)
		case "POST /play":
			err := fake.Set(r.Context(), jellyfinfake.State{Sessions: []jellyfinfake.Session{{
				UserID: user.ID, User: user.Name, Client: "Jellyfin Web", Device: "Firefox", DeviceID: "e2e-device",
				Address: "192.0.2.10", Item: &item, Position: time.Minute,
			}}})
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		case "POST /history": // plays too old to have been watched by the test
			if err := seed(r.Context(), *database, user.ID); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}
	server := &http.Server{Addr: *control, Handler: http.HandlerFunc(handle), ReadHeaderTimeout: 5 * time.Second}
	log.Print(server.ListenAndServe())
}

// history is a film watched in two parts three days ago, and another forty days
// ago, by the user $1 names.
const history = `insert into play (id, server_id, user_id, jellyfin_item_id, title, class, started_at, stopped_at,
		last_observed_at, play_ms, percent, source, state, group_id)
	select p.id, u.server_id, u.id, p.item, p.title, 'movie', now() - p.ago, now() - p.ago + interval '20 minutes',
		now(), 1200000, 50, 'live', 'closed', p.grouped
	from jellyfin_user u, (values
		('00000000-0000-4000-8000-00000000e2e1'::uuid, 'seeded', 'A film in two parts', interval '3 days 1 hour',
			'00000000-0000-4000-8000-00000000e2e1'::uuid),
		('00000000-0000-4000-8000-00000000e2e2', 'seeded', 'A film in two parts', interval '3 days',
			'00000000-0000-4000-8000-00000000e2e1'),
		('00000000-0000-4000-8000-00000000e2e3', 'old', 'A film of last month', interval '40 days',
			'00000000-0000-4000-8000-00000000e2e3')
	) as p (id, item, title, ago, grouped)
	where u.jellyfin_user_id = $1`

func seed(ctx context.Context, database, user string) error {
	conn, err := pgx.Connect(ctx, database)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, history, user)
	return err
}
