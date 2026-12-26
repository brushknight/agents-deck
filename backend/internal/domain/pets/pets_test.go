package pets

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The herd keeps no clock and no file: the time and the settings come with
// each look, and Dirty says when there is something to keep.
func TestHerdTakesTheClockAndSettings(t *testing.T) {
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	h := NewHerd(nil)
	if h.Pets == nil || h.Dirty {
		t.Fatalf("a new herd: %+v", h)
	}
	c := Config{On: true, FirstLevel: 10_000, Step: 2}
	h.Feed(at, c, []Sight{{ID: "a1", Session: "s1", Tokens: model.Tokens{Input: 20_000}}})
	if !h.Dirty || h.Pets["a1"].Ate != 20_000 || !h.Pets["a1"].Clock.Equal(at) {
		t.Fatalf("fed: %+v", h.Pets["a1"])
	}
	h.Dirty = false
	off := c
	off.On = false
	if err := h.Hatch(at, off, "a1"); err != ErrNotReady || h.Dirty || h.Pets["a1"].Name != "" {
		t.Fatalf("a ready egg while pets are off: %v, dirty %v", err, h.Dirty)
	}
	if err := h.Hatch(at, c, "b2"); err != ErrNotReady || h.Dirty {
		t.Errorf("no such egg: %v, dirty %v", err, h.Dirty)
	}
	if err := h.Hatch(at, c, "a1"); err != nil || !h.Dirty {
		t.Fatalf("hatch: %v, dirty %v", err, h.Dirty)
	}
	// Level 2 at 20k with these settings, whatever the defaults say.
	if p := h.View(at.Add(13*time.Hour), c, model.Agent{ID: "a1"}); p.Level != 2 || p.Hearts != 3 || p.Name == "" || !p.HatchedAt.Equal(at) {
		t.Errorf("view 13 h later: %+v", p)
	}
	if h.View(at, Config{}, model.Agent{ID: "a1"}) != nil {
		t.Error("pets off: no pet")
	}
	if err := h.Hatch(at, Config{}, "a1"); err != ErrNotReady {
		t.Errorf("hatching while off: %v", err)
	}
}

// A pet of an agent gone for more than ForgetAfter is dropped; one gone
// for less is kept.
func TestHerdForgets(t *testing.T) {
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	h := NewHerd(map[string]*Pet{"old": {Last: at.Add(-ForgetAfter - time.Second)}, "recent": {Last: at.Add(-ForgetAfter)}})
	h.Feed(at, Defaults(), nil)
	if _, ok := h.Pets["old"]; ok || !h.Dirty {
		t.Errorf("a month gone: %v, dirty %v", h.Pets, h.Dirty)
	}
	if _, ok := h.Pets["recent"]; !ok {
		t.Error("not yet a month: dropped")
	}
}
