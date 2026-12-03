package jellyfinfake

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/coder/websocket"
)

const (
	// keepAliveSeconds is what Jellyfin names in ForceKeepAlive; it drops a
	// client silent for that long.
	keepAliveSeconds = 60
	writeTimeout     = 5 * time.Second
	keepAlive        = `{"MessageType":"KeepAlive"}`
)

type socket struct {
	conn       *websocket.Conn
	subscribed bool
}

func (f *Fake) serveSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	s := &socket{conn: conn}
	f.mu.Lock()
	f.sockets = append(f.sockets, s)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.sockets = slices.DeleteFunc(f.sockets, func(other *socket) bool { return other == s })
		f.mu.Unlock()
		_ = conn.CloseNow()
	}()

	greeting, err := json.Marshal(object{"MessageType": "ForceKeepAlive", "Data": keepAliveSeconds})
	if err != nil || f.write(r.Context(), s, greeting) != nil {
		return
	}
	for {
		_, data, err := conn.Read(r.Context())
		if err != nil || f.handle(r.Context(), s, data) != nil {
			return
		}
	}
}

// handle records a client's message and answers it as Jellyfin would.
func (f *Fake) handle(ctx context.Context, s *socket, data []byte) error {
	f.mu.Lock()
	f.received = append(f.received, string(data))
	f.mu.Unlock()
	var message struct{ MessageType string }
	if json.Unmarshal(data, &message) != nil {
		return nil
	}
	switch message.MessageType {
	case "KeepAlive":
		return f.write(ctx, s, []byte(keepAlive))
	case "SessionsStart":
		f.mu.Lock()
		s.subscribed = true
		close(f.changed)
		f.changed = make(chan struct{})
		f.mu.Unlock()
		current, err := f.sessionsMessage()
		if err != nil {
			return err
		}
		return f.write(ctx, s, current)
	}
	return nil
}

func (f *Fake) sessionsMessage() ([]byte, error) {
	body, err := f.Document("GET /Sessions")
	if err != nil {
		return nil, err
	}
	return json.Marshal(object{"MessageType": "Sessions", "MessageId": serverID, "Data": json.RawMessage(body)})
}

// write is the only way the fake speaks, so that Silence covers everything.
func (f *Fake) write(ctx context.Context, s *socket, message []byte) error {
	if f.silent() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return s.conn.Write(ctx, websocket.MessageText, message)
}

func (f *Fake) subscribers() ([]*socket, <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*socket
	for _, s := range f.sockets {
		if s.subscribed {
			out = append(out, s)
		}
	}
	return out, f.changed
}

// Send writes bytes to every websocket subscriber as they are.
func (f *Fake) Send(ctx context.Context, message []byte) error {
	subscribers, _ := f.subscribers()
	var errs []error
	for _, s := range subscribers {
		errs = append(errs, f.write(ctx, s, message))
	}
	return errors.Join(errs...)
}

// WaitForSubscribers returns when n websockets have sent SessionsStart.
func (f *Fake) WaitForSubscribers(ctx context.Context, n int) error {
	for {
		subscribers, changed := f.subscribers()
		if len(subscribers) >= n {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

// Received are the websocket messages clients have sent, in order.
func (f *Fake) Received() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.received)
}

func (f *Fake) closeSockets() {
	f.mu.Lock()
	open := f.sockets
	f.sockets = nil
	f.mu.Unlock()
	for _, s := range open {
		_ = s.conn.CloseNow()
	}
}
