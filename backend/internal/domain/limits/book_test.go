package limits

import (
	"reflect"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The Book takes the clock from its caller: a hit whose reset is before now
// is dropped, a window past its reset at now shows as reset.
func TestBookClockPassedIn(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	var b Book
	if b.Hit("claude", "p", Hit{ID: "seven_day", ResetsAt: now.Add(-time.Second)}, now, now) {
		t.Error("a hit already over was recorded")
	}
	if !b.Hit("claude", "p", Hit{ID: "seven_day", Label: "week", ResetsAt: now.Add(time.Hour)}, now, now) {
		t.Fatal("a hit was not recorded")
	}
	if ls := b.State(nil, now); len(ls) != 1 || ls[0].Level != "out" {
		t.Fatalf("now: %+v", ls)
	}
	if ls := b.State(nil, now.Add(2*time.Hour)); len(ls) != 1 || !ls[0].Windows[0].Reset || ls[0].Level != "ok" {
		t.Errorf("after the reset: %+v", ls)
	}
}

// Sets come out in a stable order and go back in the same, with the shown
// fields worked out again and empty ids left out.
func TestSetsRestore(t *testing.T) {
	at := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	sets := []Set{
		{Tool: "claude", Place: "b", AsOf: at, Windows: []model.LimitWindow{{ID: "z", Used: 3}, {ID: "a", Used: 1, Level: "near", Reset: true, Hidden: true}}},
		{Tool: "claude", Place: "a", Plan: "pro", Source: "statusline", AsOf: at},
		{Tool: "", Place: "x"},
		{Tool: "codex", Place: "a", Windows: []model.LimitWindow{{ID: ""}}},
	}
	var b Book
	b.Restore(sets)
	got := b.Sets()
	want := []Set{
		{Tool: "claude", Place: "a", Plan: "pro", Source: "statusline", AsOf: at},
		{Tool: "claude", Place: "b", AsOf: at, Windows: []model.LimitWindow{{ID: "a", Used: 1}, {ID: "z", Used: 3}}},
		{Tool: "codex", Place: "a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sets %+v\nwant %+v", got, want)
	}
	var empty Book
	if empty.Sets() != nil {
		t.Error("an empty book has sets")
	}
}
