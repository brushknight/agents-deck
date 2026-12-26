package mdns

import (
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

// From the P12 review: legacy (port != 5353) queries from an off-link
// address, many of them, get no unicast reply at all: the deck is no
// reflector.
func TestOffLinkQueryIsNotReflected(t *testing.T) {
	lan := NewMemNet()
	run(t, lan.Join(ip5, netip.MustParseAddr("2001:db8::5")), Config{Self: Instance{Name: "attic", CA: fpAttic, Port: 7341}, Announce: true})
	victim := netip.MustParseAddr("198.51.100.7") // not on the LAN
	sink := lan.Join(victim)
	time.Sleep(50 * time.Millisecond)
	for len(sink.Packets()) > 0 {
		<-sink.Packets()
	}
	q, _ := message{id: 7, questions: []question{{name: service, qtype: typePTR}}}.pack()
	const n = 40
	for range n {
		lan.Send(q, netip.AddrPortFrom(victim, 53))
	}
	got := 0
	end := time.After(2 * time.Second)
loop:
	for {
		select {
		case p := <-sink.Packets():
			if m, err := unpack(p.Data); err == nil && m.id == 7 && m.response {
				got++
			}
		case <-end:
			break loop
		}
	}
	if got != 0 {
		t.Errorf("%d unicast replies to an off-link source", got)
	}
}

// From the P12 recheck: Active on, then off, sends one goodbye and nothing
// more while off (questions unanswered); on again announces again.
func TestActiveToggleGoesQuietThenBack(t *testing.T) {
	lan := NewMemNet()
	var act atomic.Bool
	act.Store(true)
	deck := lan.Join(ip5)
	var f found
	run(t, lan.Join(ip9), Config{Self: Instance{Name: "studio", CA: fpOther, Port: 7341}, Found: f.add})
	run(t, deck, Config{Self: Instance{Name: "attic", CA: fpAttic, Port: 7341}, Announce: true,
		Active: act.Load, ActiveEvery: 20 * time.Millisecond, QueryEvery: time.Hour})
	time.Sleep(1300 * time.Millisecond)
	act.Store(false)
	eventually(t, "goodbye", func() bool { return f.has(func(in Instance) bool { return in.Name == "attic" && in.TTL == 0 }) })
	time.Sleep(100 * time.Millisecond)
	before := deck.Sent()
	for range 5 {
		lan.Send(query(), netip.AddrPortFrom(ip9, Port))
		time.Sleep(300 * time.Millisecond)
	}
	if d := deck.Sent() - before; d != 0 {
		t.Errorf("%d multicasts while inactive", d)
	}
	act.Store(true)
	f.mu.Lock()
	n := len(f.in)
	f.mu.Unlock()
	eventually(t, "announces again", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.in) > n && f.in[len(f.in)-1].TTL > 0 })
}
