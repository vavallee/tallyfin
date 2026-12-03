package jellyfin

import "github.com/coder/websocket" // want "depguard"

// Socket dials past the API manager.
func Socket() { websocket.Dial() }
