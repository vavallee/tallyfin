// Command fakejellyfin runs the fake Jellyfin server for the end-to-end test,
// with an address where the test scripts what plays. It is not part of the
// product.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/vavallee/tallyfin/internal/testfake/fixture"
	jellyfinfake "github.com/vavallee/tallyfin/internal/testfake/jellyfin"
)

func main() {
	control := flag.String("control", "127.0.0.1:58200", "where the test controls the fake")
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
		default:
			http.NotFound(w, r)
		}
	}
	server := &http.Server{Addr: *control, Handler: http.HandlerFunc(handle), ReadHeaderTimeout: 5 * time.Second}
	log.Print(server.ListenAndServe())
}
