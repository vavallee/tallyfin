// Package jellyfin is the typed Jellyfin client. It sends every request, and
// opens the websocket, through internal/outbound, which holds the server's
// address and credential: this package never sees either, so it cannot put the
// key in a URL.
package jellyfin
