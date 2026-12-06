package live

import "errors"

// Position places an event in the order of one broker's life. A new broker has
// a new Epoch, so a position from before a restart is never taken for one
// after it.
type Position struct{ Epoch, Seq uint64 }

// String is the form clients send back as Last-Event-ID.
func (p Position) String() string { return "" }

// ParsePosition reads what String wrote.
func ParsePosition(string) (Position, bool) { return Position{}, false }

// Resync is the type of the event that says the client must read the whole
// state again: it missed more than is kept, or its stream ended because it
// could not keep up.
const Resync = "resync"

// Event is something that happened, for the clients allowed to know of it.
type Event struct {
	Position Position
	Type     string
	// Server and User say whose it is: the Jellyfin user of a play. An event
	// with no User belongs to no one and only a caller who may see everything
	// is told of it.
	Server int64
	User   string
	Play   string
	Data   any
}

// Filter says whether a subscriber may be told of an event.
type Filter func(Event) bool

// ErrOverflow ends a subscription that did not read fast enough.
var ErrOverflow = errors.New("the subscriber did not keep up")

// Broker hands events to subscribers.
type Broker struct{}

// New returns a broker that keeps the last history events and lets each
// subscriber hold buffer events unread.
func New(history, buffer int) *Broker { return &Broker{} }

// Publish gives the event the next position and delivers it.
func (b *Broker) Publish(Event) Position { return Position{} }

// Subscription is one subscriber's events.
type Subscription struct{ events chan Event }

// Subscribe starts delivering events that allow accepts. With after, the events
// kept since it come first, or a Resync event when they cannot be told.
func (b *Broker) Subscribe(allow Filter, after *Position) *Subscription {
	closed := make(chan Event)
	close(closed)
	return &Subscription{events: closed}
}

// Events is closed when the subscription ends; Err then says why.
func (s *Subscription) Events() <-chan Event { return s.events }

// SetFilter changes who the next events are for.
func (s *Subscription) SetFilter(Filter) {}

// Allowed applies the current filter.
func (s *Subscription) Allowed(Event) bool { return false }

// Err is nil after Close and ErrOverflow after a drop.
func (s *Subscription) Err() error { return nil }

// Close ends the subscription. It may be called more than once.
func (s *Subscription) Close() {}
