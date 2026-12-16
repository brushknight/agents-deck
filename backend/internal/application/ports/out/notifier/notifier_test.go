package notifier

import (
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
)

// A tick topic keeps one waiting: any number of changes is one "read
// again", and the next change after a read is one more.
func TestTicksCoalesce(t *testing.T) {
	h := New()
	c, stop := Subscribe(h, Deck)
	defer stop()
	for range 5 {
		Publish(h, Deck, Tick{})
	}
	<-c
	select {
	case <-c:
		t.Fatal("five changes were two ticks")
	default:
	}
	Publish(h, Deck, Tick{})
	select {
	case <-c:
	default:
		t.Fatal("a change after a read was lost")
	}
}

// Each topic reaches only its own subscribers, every one of them, once.
func TestTopicsAreApart(t *testing.T) {
	h := New()
	links1, s1 := Subscribe(h, MapLinks)
	links2, s2 := Subscribe(h, MapLinks)
	spots, s3 := Subscribe(h, MapSpots)
	deck, s4 := Subscribe(h, Deck)
	defer func() { s1(); s2(); s3(); s4() }()
	Publish(h, MapLinks, Tick{})
	for i, c := range []<-chan Tick{links1, links2} {
		select {
		case <-c:
		default:
			t.Errorf("links subscriber %d missed the change", i)
		}
	}
	for name, c := range map[string]<-chan Tick{"spots": spots, "deck": deck, "links1 again": links1} {
		select {
		case <-c:
			t.Errorf("%s heard a links change", name)
		default:
		}
	}
}

// A payload topic keeps its order and depth; past that a slow subscriber
// misses events, and never holds up the publisher or the others.
func TestPayloadsInOrderAndASlowReaderBlocksNobody(t *testing.T) {
	h := New()
	slow, s1 := Subscribe(h, Traffic) // never read until the end
	defer s1()
	fast, s2 := Subscribe(h, Traffic)
	defer s2()
	var got []string
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for e := range fast {
			got = append(got, e.To)
			if len(got) == 100 {
				return
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		for i := range 100 {
			Publish(h, Traffic, traffic.Event{From: "web", To: string(rune('A' + i%26))})
			time.Sleep(50 * time.Microsecond)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a slow subscriber held up the publisher")
	}
	wg.Wait()
	for i, to := range got {
		if to != string(rune('A'+i%26)) {
			t.Fatalf("event %d is %s: out of order", i, to)
		}
	}
	if len(slow) != 64 {
		t.Errorf("the slow subscriber kept %d, want 64", len(slow))
	}
	if first := <-slow; first.To != "A" {
		t.Errorf("the slow subscriber's first is %s", first.To)
	}
}

// After cancel nothing more arrives, cancel twice is fine, and nothing is
// left listening.
func TestCancel(t *testing.T) {
	h := New()
	c, stop := Subscribe(h, Machines)
	stop()
	stop()
	Publish(h, Machines, Machine{Kind: "machines"})
	select {
	case e := <-c:
		t.Errorf("after cancel: %+v", e)
	default:
	}
	if n := h.Listeners(Machines.Name()); n != 0 {
		t.Errorf("%d left", n)
	}
}

// A nil notifier tells nobody and never blocks.
func TestNilNotifier(t *testing.T) {
	Publish[Tick](nil, Deck, Tick{})
	Tell(nil, MapSpots)()
	c, stop := Subscribe[Tick](nil, Deck)
	stop()
	select {
	case <-c:
		t.Error("a nil notifier ticked")
	default:
	}
}

// Tell and Sender publish on their topic.
func TestTellAndSender(t *testing.T) {
	h := New()
	c, stop := Subscribe(h, MapSpots)
	defer stop()
	p, stop2 := Subscribe(h, Traffic)
	defer stop2()
	Tell(h, MapSpots)()
	Sender(h, Traffic)(traffic.Event{To: "k3f9a2"})
	<-c
	if e := <-p; e.To != "k3f9a2" {
		t.Errorf("sent %+v", e)
	}
}

// Each topic keeps as many waiting as before: one tick for the deck and
// the map, 64 traffic events, 16 machine events.
func TestDepths(t *testing.T) {
	h := New()
	for name, n := range map[string]int{"deck": fill(h, Deck, Tick{}), "map.links": fill(h, MapLinks, Tick{}),
		"map.spots": fill(h, MapSpots, Tick{}), "traffic": fill(h, Traffic, traffic.Event{To: "k3f9a2"}),
		"machines": fill(h, Machines, Machine{Kind: "machines"})} {
		want := map[string]int{"deck": 1, "map.links": 1, "map.spots": 1, "traffic": 64, "machines": 16}[name]
		if n != want {
			t.Errorf("%s keeps %d waiting, want %d", name, n, want)
		}
	}
}

// fill publishes 100 on t to a subscriber that doesn't read, and is how
// many it kept.
func fill[T any](h *Hub, t Topic[T], v T) int {
	c, stop := Subscribe(h, t)
	defer stop()
	for range 100 {
		Publish(h, t, v)
	}
	return len(c)
}
