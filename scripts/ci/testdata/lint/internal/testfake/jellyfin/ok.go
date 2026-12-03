// Package jellyfinfake serves websockets, so it may import the library.
package jellyfinfake

import "github.com/coder/websocket"

// Serve is allowed here.
func Serve() { websocket.Dial() }
