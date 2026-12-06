// Package live carries events from ingest to the clients that watch them
// (docs/ARCHITECTURE.md 3.7). It keeps the last events so that a client that
// lost its connection can ask for those it missed, and it never waits for a
// slow client.
package live
