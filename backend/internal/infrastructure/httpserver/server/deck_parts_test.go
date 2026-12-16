package server

import (
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// addLiveCtl is a controller that can add sessions started by hand.
type addLiveCtl struct {
	fakeCtl
	slots []int
}

func (c *addLiveCtl) LiveJSON() any { return []any{} }
func (c *addLiveCtl) AddLive(_ string, slot int) error {
	c.slots = append(c.slots, slot)
	return nil
}

// A session added with no slot, or one out of range, goes in the first
// free slot (-1), not slot 0.
func TestDeck_AddSessionSlot(t *testing.T) {
	s, _ := newTestServer()
	ctl := &addLiveCtl{}
	s.Ctl = ctl
	for _, body := range []string{"", `{}`, `{"slot": -3}`, `{"slot": 99999}`, `{"slot": 4}`} {
		if w := do(s.UnixHandler(nil), "POST", "/v1/live/s1/add", body, nil); w.Code != http.StatusNoContent {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if want := []int{-1, -1, -1, -1, 4}; !reflect.DeepEqual(ctl.slots, want) {
		t.Errorf("slots %v, want %v", ctl.slots, want)
	}
}

// The magic trick's port keeps who holds the agents, and its own copy of
// what the giver shows.
func TestDeck_StashPort(t *testing.T) {
	s, _ := newTestServer()
	h := heldStash{s}
	if !h.Hold("small-board", []string{"a1"}) || s.held.holder != "small-board" {
		t.Errorf("holder %q", s.held.holder)
	}
	ids := []string{"a1", "a2"}
	h.Shows(ids)
	ids[0] = "zz"
	if s.held.view[0] != "a1" {
		t.Errorf("Shows kept the caller's slice: %v", s.held.view)
	}
}

// The giver's view keeps at most 16 agents, however many it sends.
func TestDeck_MagicViewKeeps16(t *testing.T) {
	s, _ := newTestServer()
	giver, _ := s.Devices.Board("aa:01", "wall-panel", "1.0.0")
	receiver, _ := s.Devices.Board("aa:02", "small-board", "1.0.0")
	s.Devices.SetMotion(receiver.Name, true)
	if err := s.Devices.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 20; i++ {
		ids = append(ids, `"a`+strconv.Itoa(i)+`"`)
	}
	g := devices.Device{Name: giver.Name, Scope: access.Act} // as an act board
	if code, out := asDevice(s, g, "POST", "/v1/magic/view", []byte(`{"ids": [`+strings.Join(ids, ",")+`]}`)); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, out)
	}
	if n := len(s.held.view); n != stashMax {
		t.Errorf("the view keeps %d", n)
	}
}
