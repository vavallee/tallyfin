package jellyfin

import (
	"context"
	"encoding/json"
	"time"
)

// Message types a subscriber acts on.
const (
	MessageSessions           = "Sessions"
	MessageServerRestarting   = "ServerRestarting"
	MessageServerShuttingDown = "ServerShuttingDown"
)

// Event is a message from the server.
type Event struct {
	Type     string
	Sessions []Session // for MessageSessions
	Data     json.RawMessage
}

// Subscription is an open websocket that reports sessions.
type Subscription struct{}

// Subscribe opens the websocket and asks for sessions at most every interval.
func (c *Client) Subscribe(context.Context, time.Duration) (*Subscription, error) {
	return nil, errTodo
}

// Next returns the next event. Any error ends the subscription.
func (s *Subscription) Next(context.Context) (Event, error) { return Event{}, errTodo }

// Close ends the subscription.
func (s *Subscription) Close() error { return nil }
