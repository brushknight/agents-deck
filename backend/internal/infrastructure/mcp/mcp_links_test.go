package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

func TestHierarchy(t *testing.T) {
	now := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	on := map[string]model.Agent{}
	for id, rank := range map[string]int{"top": 90, "lead": 80, "a": 60, "b": 60, "x": 40, "y": 30, "z": 30, "peer": 80, "boss": 95} {
		on[id] = model.Agent{ID: id, Title: id + " title", Status: model.Idle, Rank: rank}
	}
	w := on["y"]
	w.Status, w.StatusSince, w.Stuck = model.Waiting, now.Add(-12*time.Minute), true
	on["y"] = w
	g := map[string][]string{}
	for _, l := range [][2]string{{"lead", "a"}, {"lead", "b"}, {"a", "x"}, {"b", "x"}, {"x", "y"}, {"a", "b"}, {"lead", "peer"}, {"lead", "boss"}, {"y", "z"}} {
		g[l[0]] = append(g[l[0]], l[1])
		g[l[1]] = append(g[l[1]], l[0])
	}
	got := hierarchy([]string{"lead"}, g, on, now)
	want := `lead "lead title" idle rank 80
  a "a title" idle rank 60
    x "x title" idle rank 40
      y "y title" waiting rank 30 waited 12m0s stuck
  b "b title" idle rank 60
    x (again)
connected, same or higher rank:
  boss "boss title" idle rank 95
  peer "peer title" idle rank 80
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// Equal ranks (y and z) are connected, not below; a and b are too.
	if got := hierarchy([]string{"z"}, g, on, now); !strings.Contains(got, "nobody below") || !strings.Contains(got, "connected") {
		t.Errorf("z:\n%s", got)
	}
	// Tops: agents with no link above, highest rank first (peer is level
	// with lead, z with y).
	if got := tops(g, on); strings.Join(got, " ") != "boss top peer z" {
		t.Errorf("tops: %v", got)
	}
}
