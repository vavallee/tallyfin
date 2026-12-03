package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/vavallee/tallyfin/internal/domain/upstream"
	"github.com/vavallee/tallyfin/internal/outbound"
)

// Message types a subscriber acts on. Others are passed on as they come.
const (
	MessageSessions           = "Sessions"
	MessageServerRestarting   = "ServerRestarting"
	MessageServerShuttingDown = "ServerShuttingDown"

	messageKeepAlive      = "KeepAlive"
	messageForceKeepAlive = "ForceKeepAlive"
)

// Event is a message from the server.
type Event struct {
	Type     string
	Sessions []Session // for MessageSessions
	Data     json.RawMessage
}

// Subscription is an open websocket that reports sessions.
type Subscription struct {
	socket   *outbound.Socket
	upstream int64
	silence  time.Duration
	stop     context.CancelFunc
	alive    sync.WaitGroup
}

// Subscribe opens the websocket and asks for sessions at most every interval.
// The server sends none until something changes, so read Sessions as well.
func (c *Client) Subscribe(ctx context.Context, interval time.Duration) (*Subscription, error) {
	socket, err := c.api.Dial(ctx, c.upstream, get("/socket"))
	if err != nil {
		return nil, err
	}
	// Data is "initial delay,interval" in milliseconds.
	start := fmt.Sprintf(`{"MessageType":"SessionsStart","Data":"0,%d"}`, interval.Milliseconds())
	if err := socket.Write(ctx, []byte(start)); err != nil {
		return nil, errors.Join(err, socket.Close())
	}
	alive, stop := context.WithCancel(context.WithoutCancel(ctx))
	s := &Subscription{socket: socket, upstream: c.upstream, silence: c.Silence, stop: stop}
	s.alive.Go(func() { s.keepAlive(alive, c.KeepAlive) })
	return s, nil
}

// keepAlive tells the server the client is there. A failed write needs no
// handling: the same failure ends Next.
func (s *Subscription) keepAlive(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.socket.Write(ctx, []byte(`{"MessageType":"KeepAlive"}`)) != nil {
				return
			}
		}
	}
}

// Next returns the next event, ending after Silence without any message. Any
// error, ctx ending included, ends the subscription.
func (s *Subscription) Next(ctx context.Context) (Event, error) {
	for {
		data, err := s.read(ctx)
		if err != nil {
			return Event{}, err
		}
		event, err := decodeEvent(data)
		if err != nil {
			return Event{}, &outbound.Error{Upstream: s.upstream, Outcome: upstream.Invalid}
		}
		if event.Type != messageKeepAlive && event.Type != messageForceKeepAlive {
			return event, nil
		}
	}
}

func (s *Subscription) read(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, s.silence)
	defer cancel()
	return s.socket.Read(ctx)
}

func decodeEvent(data []byte) (Event, error) {
	var message struct {
		MessageType string          `json:"MessageType"`
		Data        json.RawMessage `json:"Data"`
	}
	if err := json.Unmarshal(data, &message); err != nil || message.MessageType == "" {
		return Event{}, errors.New("not a message")
	}
	event := Event{Type: message.MessageType, Data: message.Data}
	if event.Type != MessageSessions {
		return event, nil
	}
	var err error
	event.Sessions, err = DecodeSessions(message.Data)
	return event, err
}

// Close ends the subscription.
func (s *Subscription) Close() error {
	s.stop()
	err := s.socket.Close()
	s.alive.Wait()
	return err
}
