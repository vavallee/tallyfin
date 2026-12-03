package outbound

import (
	"context"
	"errors"
)

var errTodo = errors.New("not implemented")

// Socket is an open websocket to an upstream.
type Socket struct{}

// Dial opens a websocket under the same policy as Do.
func (m *Manager) Dial(context.Context, int64, Request) (*Socket, error) { return nil, errTodo }

// Read returns the next message.
func (s *Socket) Read(context.Context) ([]byte, error) { return nil, errTodo }

// Write sends a message.
func (s *Socket) Write(context.Context, []byte) error { return errTodo }

// Close drops the connection.
func (s *Socket) Close() error { return nil }
