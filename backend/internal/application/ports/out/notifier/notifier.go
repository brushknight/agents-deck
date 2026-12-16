// Package notifier is how the deck tells its screens that something
// changed: one in-process Notifier with topics, in place of a subscribe
// mechanism in each part. A write publishes on its topic; /v1/events, Deck
// Link sessions, the pets, the map's placing and the machines' link
// subscribe.
//
// Delivery is today's meaning: never blocking the writer. A tick topic
// (deck, the map's links and spots) is buffered one deep, so a subscriber
// that is busy gets one "read again" for any number of changes. A topic with
// a payload (traffic, machines) is buffered deeper, and a subscriber that
// falls that far behind misses the extra ones: the next one carries the
// state. No event is ever stored.
package notifier

import (
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
)

// Topic is a kind of change, what it carries (T) and how many a subscriber
// keeps waiting before it misses one.
type Topic[T any] struct {
	name  string
	depth int
}

// Name is the topic's name.
func (t Topic[T]) Name() string { return t.name }

// Tick is what a topic carries when it only says "read again".
type Tick = struct{}

// Machine is a change on the machines' link (/v1/events "machines" and
// "machine.ask"). Its JSON is the event's body for machine.ask.
type Machine struct {
	Kind    string `json:"kind"`
	Machine string `json:"machine,omitempty"`
	Since   string `json:"since,omitempty"`
}

// The topics. The map has two, so a change to the links and one to the
// spots each still get their own "map" event, as when each kept its own
// subscribers.
var (
	Deck     = Topic[Tick]{"deck", 1}              // an agent changed (the store)
	MapLinks = Topic[Tick]{"map.links", 1}         // the links between agents changed
	MapSpots = Topic[Tick]{"map.spots", 1}         // a tile's spot, the zoom or the centre changed
	Traffic  = Topic[traffic.Event]{"traffic", 64} // one call aimed at an agent
	Machines = Topic[Machine]{"machines", 16}      // another machine's state changed, or one is asked about
)

// Notifier publishes changes and lets a reader subscribe to them. A topic's
// typed helpers (Publish, Subscribe) are how code uses it.
type Notifier interface {
	// Publish hands v to every subscriber of topic, without waiting.
	Publish(topic string, v any)
	// Listen calls deliver with every value published on topic from now on,
	// until the returned cancel. deliver never blocks.
	Listen(topic string, deliver func(v any)) (cancel func())
}

// Publish tells t's subscribers v. A nil notifier tells nobody.
func Publish[T any](n Notifier, t Topic[T], v T) {
	if n != nil {
		n.Publish(t.name, v)
	}
}

// Tell is a function that publishes a tick on t (for a part that can't
// import this package: links, the map's spots).
func Tell(n Notifier, t Topic[Tick]) func() {
	return func() { Publish(n, t, Tick{}) }
}

// Sender is a function that publishes v on t.
func Sender[T any](n Notifier, t Topic[T]) func(T) {
	return func(v T) { Publish(n, t, v) }
}

// Subscribe is a channel that gets what t publishes from now on (a full
// channel misses it), and the function that stops it. On a nil notifier the
// channel never gets anything.
func Subscribe[T any](n Notifier, t Topic[T]) (<-chan T, func()) {
	c := make(chan T, t.depth)
	if n == nil {
		return c, func() {}
	}
	cancel := n.Listen(t.name, func(v any) {
		x, _ := v.(T)
		select {
		case c <- x:
		default: // one waiting (or depth waiting) is enough; the writer never waits
		}
	})
	return c, cancel
}

// Hub is the in-process Notifier.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[*listener]struct{}
}

type listener struct{ deliver func(any) }

// New is a hub with no subscribers.
func New() *Hub { return &Hub{subs: map[string]map[*listener]struct{}{}} }

// Publish delivers v to every listener of topic. It holds the hub's lock
// while it delivers, so a cancel that returned gets nothing more; delivery
// never blocks, so a publisher may hold its own lock (the store does).
func (h *Hub) Publish(topic string, v any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for l := range h.subs[topic] {
		l.deliver(v)
	}
}

// Listen adds deliver to topic until cancel (which may be called more than
// once).
func (h *Hub) Listen(topic string, deliver func(any)) func() {
	l := &listener{deliver: deliver}
	h.mu.Lock()
	if h.subs[topic] == nil {
		h.subs[topic] = map[*listener]struct{}{}
	}
	h.subs[topic][l] = struct{}{}
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.subs[topic], l)
		h.mu.Unlock()
	}
}

// Listeners is how many listen on topic now (tests: nothing is left behind).
func (h *Hub) Listeners(topic string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[topic])
}

var _ Notifier = (*Hub)(nil)
