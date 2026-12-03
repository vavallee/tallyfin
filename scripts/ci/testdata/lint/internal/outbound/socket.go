package outbound

import "github.com/coder/websocket"

// Socket is where the library is dialled.
func Socket() { websocket.Dial() }
