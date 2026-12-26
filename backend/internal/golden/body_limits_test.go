package golden

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// padTo pads a one-field JSON body with spaces after the colon to n bytes:
// open is up to and with the colon, value the rest ("12}").
func padTo(n int, open, value string) string {
	return open + strings.Repeat(" ", n-len(open)-len(value)) + value
}

// A project change reads 1024 bytes of body: a body of 1024 goes through,
// one byte more is cut short and refused with the words of a body that
// doesn't read.
func TestProjectBodyLimit(t *testing.T) {
	d := newDeck(t, false)
	path := "/v1/agents/" + idle + "/project"
	ok := padTo(1024, `{"project":`, `"docs"}`)
	if w := d.local("PUT", path, ok, nil); w.Code != 204 {
		t.Fatalf("1024 bytes: %d %s", w.Code, w.Body)
	}
	long := padTo(1025, `{"project":`, `"docs"}`)
	w := d.local("PUT", path, long, nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `body must be {\"project\"`) {
		t.Fatalf("1025 bytes: %d %s", w.Code, w.Body)
	}
}

// A handoff reads 1024 bytes of body, the same way.
func TestHandoffBodyLimit(t *testing.T) {
	d := newDeck(t, false)
	path := "/v1/agents/" + idle + "/handoff"
	ok := padTo(1024, `{"account":`, `"personal"}`)
	if w := d.local("POST", path, ok, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"id"`) {
		t.Fatalf("1024 bytes: %d %s", w.Code, w.Body)
	}
	long := padTo(1025, `{"account":`, `"personal"}`)
	w := d.local("POST", path, long, nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `body must be {\"account\"`) {
		t.Fatalf("1025 bytes: %d %s", w.Code, w.Body)
	}
}

// Slot 0, the first place on the deck, is a place an agent may move to.
func TestMoveToSlotZero(t *testing.T) {
	d := newDeck(t, false)
	if w := d.local("POST", "/v1/agents/"+busy+"/move", `{"slot": 0}`, nil); w.Code != 204 {
		t.Fatalf("move to 0: %d %s", w.Code, w.Body)
	}
	var st model.State
	if err := json.Unmarshal(d.local("GET", "/v1/state", "", nil).Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	for _, a := range st.Agents {
		if a.ID == busy && a.Slot != 0 {
			t.Fatalf("%s is at %d, want 0", busy, a.Slot)
		}
	}
}

// A new order reads 16384 bytes of body: a body of 16384 goes through, one
// byte more is cut short and refused.
func TestOrderBodyLimit(t *testing.T) {
	d := newDeck(t, false)
	ok := padTo(16384, `{"ids":`, `["`+busy+`", "`+idle+`"]}`)
	if w := d.local("POST", "/v1/order", ok, nil); w.Code != 204 {
		t.Fatalf("16384 bytes: %d %s", w.Code, w.Body)
	}
	long := padTo(16385, `{"ids":`, `["`+busy+`", "`+idle+`"]}`)
	if w := d.local("POST", "/v1/order", long, nil); w.Code != 400 || !strings.Contains(w.Body.String(), `body must be {\"ids\"`) {
		t.Fatalf("16385 bytes: %d %s", w.Code, w.Body)
	}
}

// A deck that keeps no map positions doesn't read a move's body: a bad
// one is answered as a good one is, by the map service's refusal.
func TestPositionsBodyUnreadWithoutPositions(t *testing.T) {
	d := newDeck(t, false)
	d.srv.Positions = nil
	good := d.local("PUT", "/v1/map/positions", `{"zoom": 1}`, nil)
	bad := d.local("PUT", "/v1/map/positions", `not json`, nil)
	if good.Code == 204 || bad.Code != good.Code || bad.Body.String() != good.Body.String() {
		t.Fatalf("good body: %d %s; bad body: %d %s", good.Code, good.Body, bad.Code, bad.Body)
	}
}
