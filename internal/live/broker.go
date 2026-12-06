package live

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Position places an event in the order of one broker's life. A new broker has
// a new Epoch, so a position from before a restart is never taken for one
// after it.
type Position struct{ Epoch, Seq uint64 }

// String is the form clients send back as Last-Event-ID: the epoch in
// hexadecimal, a dash, the sequence number in decimal.
func (p Position) String() string {
	return strconv.FormatUint(p.Epoch, 16) + "-" + strconv.FormatUint(p.Seq, 10)
}

// ParsePosition reads what String wrote.
func ParsePosition(text string) (Position, bool) {
	epoch, seq, found := strings.Cut(text, "-")
	if !found {
		return Position{}, false
	}
	e, errEpoch := strconv.ParseUint(epoch, 16, 64)
	s, errSeq := strconv.ParseUint(seq, 10, 64)
	if errEpoch != nil || errSeq != nil {
		return Position{}, false
	}
	return Position{Epoch: e, Seq: s}, true
}

// Resync is the type of the event that says the client must read the whole
// state again: it missed more than is kept.
const Resync = "resync"

// Event is something that happened, for the clients allowed to know of it.
type Event struct {
	Position Position
	Type     string
	// Server and User say whose it is: the Jellyfin user of a play. An event
	// with no User belongs to no one and only a filter that accepts it
	// tells its subscriber.
	Server int64
	User   string
	Play   string
	Data   any
}

// Filter says whether a subscriber may be told of an event.
type Filter func(Event) bool

// ErrOverflow ends a subscription that did not read fast enough.
var ErrOverflow = errors.New("the subscriber did not keep up")

// Broker hands events to subscribers. Its methods may be called from any
// goroutine.
type Broker struct {
	epoch   uint64
	history int
	buffer  int

	mu      sync.Mutex
	seq     uint64
	kept    []Event
	members map[*Subscription]struct{}
}

// New returns a broker that keeps the last history events and lets each
// subscriber hold buffer events unread.
func New(history, buffer int) *Broker {
	return &Broker{
		epoch: uint64(time.Now().UnixNano()), history: max(history, 0), buffer: max(buffer, 1),
		members: map[*Subscription]struct{}{},
	}
}

// Publish gives the event the next position and delivers it to the
// subscribers whose filters accept it. A subscriber whose buffer is full is
// ended instead of waited for.
func (b *Broker) Publish(e Event) Position {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	e.Position = Position{Epoch: b.epoch, Seq: b.seq}
	b.kept = append(b.kept, e)
	if len(b.kept) > b.history {
		b.kept = b.kept[len(b.kept)-b.history:]
	}
	for s := range b.members {
		if !s.Allowed(e) {
			continue
		}
		select {
		case s.events <- e:
		default:
			b.end(s, ErrOverflow)
		}
	}
	return e.Position
}

// end removes s and closes its channel; the caller holds b.mu.
func (b *Broker) end(s *Subscription, why error) {
	if _, member := b.members[s]; !member {
		return
	}
	delete(b.members, s)
	s.mu.Lock()
	s.err = why
	s.mu.Unlock()
	close(s.events)
}

// Subscription is one subscriber's events.
type Subscription struct {
	broker *Broker
	events chan Event

	mu     sync.RWMutex
	filter Filter
	err    error
}

// Subscribe starts delivering events that allow accepts. With after, the
// events kept since it that allow accepts come first, or a Resync event when
// they are not all kept.
func (b *Broker) Subscribe(allow Filter, after *Position) *Subscription {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := &Subscription{broker: b, filter: allow}
	var replay []Event
	if after != nil {
		replay = b.since(*after, s)
	}
	s.events = make(chan Event, b.buffer+len(replay))
	for _, e := range replay {
		s.events <- e
	}
	b.members[s] = struct{}{}
	return s
}

// since is what a subscriber that last saw after is owed; the caller holds b.mu.
func (b *Broker) since(after Position, s *Subscription) []Event {
	oldest := b.seq - uint64(len(b.kept)) // the sequence number before the oldest kept
	if after.Epoch != b.epoch || after.Seq > b.seq || after.Seq < oldest {
		return []Event{{Type: Resync, Position: Position{Epoch: b.epoch, Seq: b.seq}}}
	}
	var owed []Event
	for _, e := range b.kept {
		if e.Position.Seq > after.Seq && s.filter(e) {
			owed = append(owed, e)
		}
	}
	return owed
}

// Events is closed when the subscription ends; Err then says why.
func (s *Subscription) Events() <-chan Event { return s.events }

// SetFilter changes who the next events are for.
func (s *Subscription) SetFilter(f Filter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.filter = f
}

// Allowed applies the current filter.
func (s *Subscription) Allowed(e Event) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.filter(e)
}

// Err is nil after Close and ErrOverflow after a drop.
func (s *Subscription) Err() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.err
}

// Close ends the subscription. It may be called more than once.
func (s *Subscription) Close() {
	s.broker.mu.Lock()
	defer s.broker.mu.Unlock()
	s.broker.end(s, nil)
}
