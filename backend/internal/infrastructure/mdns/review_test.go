package mdns

import (
	"net/netip"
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
