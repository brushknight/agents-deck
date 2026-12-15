package node

import "testing"

// OnEvent hears every event the link's subscribers hear, in order, and
// stops when it is set to nil.
func TestOnEvent(t *testing.T) {
	m := &Manager{}
	c, cancel := m.Subscribe()
	defer cancel()
	var got []Event
	m.OnEvent(func(e Event) { got = append(got, e) })
	m.lmu.Lock()
	m.publish(Event{Kind: "machines"})
	m.publish(Event{Kind: "machine.ask", Machine: "studio", Since: "2026-12-15T10:00:00Z"})
	m.lmu.Unlock()
	if len(got) != 2 || got[0].Kind != "machines" || got[1].Machine != "studio" {
		t.Fatalf("told: %+v", got)
	}
	if e := <-c; e.Kind != "machines" {
		t.Errorf("the subscriber: %+v", e)
	}
	m.OnEvent(nil)
	m.lmu.Lock()
	m.publish(Event{Kind: "machines"})
	m.lmu.Unlock()
	if len(got) != 2 {
		t.Errorf("after OnEvent(nil): %+v", got)
	}
}
