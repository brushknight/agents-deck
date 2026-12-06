package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/model"
)

func mcpAs(name string) devices.Device { return devices.Device{Name: name, Scope: devices.Admin} }

func TestMCPLinkTools(t *testing.T) {
	s := linksDeck(t)
	mid := mcpAs("mcp:main/mid")
	if out, err := toolLinkAgents(s, mid, mcpArgs{"agent_id": "low1", "other_id": "low2"}); err != nil || out != "linked low1 with low2" {
		t.Errorf("link: %q %v", out, err)
	}
	if _, err := toolLinkAgents(s, mid, mcpArgs{"agent_id": "low1", "other_id": "lead"}); err == nil || !strings.Contains(err.Error(), "not below") || strings.Contains(err.Error(), "wider scope") {
		t.Errorf("above it: %v", err)
	}
	if _, err := toolLinkAgents(s, mcpAs("mcp:main"), mcpArgs{"agent_id": "low1", "other_id": "low2"}); err == nil || !strings.Contains(err.Error(), "can't tell") {
		t.Errorf("unknown caller: %v", err)
	}
	if _, err := toolLinkAgents(s, devices.Device{Name: "mcp:looker/mid", Scope: devices.View}, mcpArgs{"agent_id": "low1", "other_id": "low2"}); err == nil || !strings.Contains(err.Error(), "wider scope") {
		t.Errorf("view token: %v", err)
	}
	if _, err := toolUnlinkAgents(s, mid, mcpArgs{"agent_id": "low2", "other_id": "low1"}); err != nil {
		t.Errorf("unlink: %v", err)
	}
	if _, err := toolSetRank(s, mid, mcpArgs{"agent_id": "low1", "rank": 59.0}); err != nil {
		t.Errorf("rank: %v", err)
	}
	for _, bad := range []mcpArgs{{"agent_id": "low1"}, {"agent_id": "low1", "rank": 5.5}, {"agent_id": "low1", "rank": 60.0}} {
		if _, err := toolSetRank(s, mid, bad); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
	if out, err := toolSetProject(s, mid, mcpArgs{"agent_id": "mid", "project": ""}); err != nil || out != "mid is in no project" {
		t.Errorf("own project: %q %v", out, err)
	}
	if out, err := toolSetProject(s, mid, mcpArgs{"agent_id": "mid", "from_folder": true}); err != nil || !strings.Contains(out, "its folder") {
		t.Errorf("from folder: %q %v", out, err)
	}
	for _, bad := range []mcpArgs{{"agent_id": "mid"}, {"agent_id": "mid", "project": "", "from_folder": true}} {
		if _, err := toolSetProject(s, mid, bad); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

func TestMCPListAgentsLinks(t *testing.T) {
	s := linksDeck(t)
	for _, l := range [][2]string{{"mid", "lead"}, {"mid", "peer"}, {"mid", "low1"}} {
		s.Links.Link(l[0], l[1])
	}
	out, err := toolListAgents(s, mcpAs("local"), mcpArgs{})
	if err != nil {
		t.Fatal(err)
	}
	var r struct{ Agents []mcpAgentRow }
	json.Unmarshal([]byte(out), &r)
	got := map[string]mcpAgentRow{}
	for _, a := range r.Agents {
		got[a.ID] = a
	}
	if m := got["mid"]; m.Rank != 60 || m.Links == nil || fmt.Sprint(m.Links.Below, m.Links.Same, m.Links.Above) != "[low1] [peer] [lead]" {
		t.Errorf("mid: %d %+v", m.Rank, m.Links)
	}
	if got["low2"].Links != nil || got["low2"].Rank != 50 {
		t.Errorf("low2: %+v", got["low2"])
	}
}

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
	got := hierarchy([]string{"lead"}, treeOpts{}, g, on, now)
	want := `lead "lead title" idle rank 80
  a "a title" idle rank 60
    x "x title" idle rank 40
      y "y title" waiting rank 30 waited 12m0s stuck
  b "b title" idle rank 60
    x (above)
connected, same or higher rank:
  boss "boss title" idle rank 95
  peer "peer title" idle rank 80
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// Equal ranks (y and z) are connected, not below; a and b are too.
	if got := hierarchy([]string{"z"}, treeOpts{}, g, on, now); !strings.Contains(got, "nobody below") || !strings.Contains(got, "connected") {
		t.Errorf("z:\n%s", got)
	}
	// Project filter: only that project's agents below.
	pa := on["a"]
	pa.Project = &model.Project{ID: "p01", Name: "Garden app"}
	on["a"] = pa
	if got := hierarchy([]string{"lead"}, treeOpts{project: "garden app"}, g, on, now); strings.Contains(got, "b \"b") || !strings.Contains(got, "a \"a") || strings.Contains(got, "x \"x") {
		t.Errorf("project:\n%s", got)
	}
	pa.Project = nil
	on["a"] = pa
	// Problems only: y is stuck, so x and a and b (on the way) stay; z and
	// the agents with nothing wrong below them go.
	q := on["z"]
	q.Rank = 20
	on["z"] = q
	e := model.Agent{ID: "e", Title: "e title", Status: model.Error, Rank: 50}
	on["e"] = e
	g["lead"] = append(g["lead"], "e")
	g["e"] = []string{"lead"}
	got = hierarchy([]string{"lead"}, treeOpts{problems: true}, g, on, now)
	want = `lead "lead title" idle rank 80
  a "a title" idle rank 60
    x "x title" idle rank 40
      y "y title" waiting rank 30 waited 12m0s stuck
  b "b title" idle rank 60
    x (above)
  e "e title" error rank 50
connected, same or higher rank:
  boss "boss title" idle rank 95
  peer "peer title" idle rank 80
`
	if got != want {
		t.Errorf("problems: got:\n%s\nwant:\n%s", got, want)
	}
	if got := hierarchy([]string{"x"}, treeOpts{problems: true}, map[string][]string{}, on, now); !strings.Contains(got, "no problems below") {
		t.Errorf("x, no problems:\n%s", got)
	}
	// Tops: agents with no link above, highest rank first (peer is level with lead).
	if got := tops(g, on, ""); strings.Join(got, " ") != "boss top peer" {
		t.Errorf("tops: %v", got)
	}
}

func TestGetHierarchyCaller(t *testing.T) {
	s := linksDeck(t)
	s.Links.Link("mid", "low1")
	if out, err := toolGetHierarchy(s, mcpAs("mcp:main/mid"), mcpArgs{}); err != nil || !strings.HasPrefix(out, "mid ") || !strings.Contains(out, "  low1 ") {
		t.Errorf("caller's: %q %v", out, err)
	}
	// No caller and no agent_id: every tree from its top agent.
	if out, err := toolGetHierarchy(s, mcpAs("mcp:main"), mcpArgs{}); err != nil || !strings.Contains(out, "mid ") || !strings.Contains(out, "  low1 ") || strings.Contains(out, "connected") {
		t.Errorf("no caller: %q %v", out, err)
	}
	if out, err := toolGetHierarchy(s, mcpAs("mcp:main"), mcpArgs{"agent_id": "low1"}); err != nil || !strings.Contains(out, "connected") {
		t.Errorf("low1: %q %v", out, err)
	}
}
