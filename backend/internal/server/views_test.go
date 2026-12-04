package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/teams"
)

func viewServer(t *testing.T) *Server {
	s := teamServer(t)
	v, err := teams.OpenViews("")
	if err != nil {
		t.Fatal(err)
	}
	s.Views = v
	return s
}

func getMapOf(t *testing.T, s *Server, view string) teams.Map {
	t.Helper()
	var m teams.Map
	w := do(s.UnixHandler(nil), "GET", "/v1/map?view="+view, "", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("map: %d %s", w.Code, w.Body)
	}
	return m
}

func TestMapViews(t *testing.T) {
	s := viewServer(t)
	h := s.UnixHandler(nil)
	if err := s.Teams.Set(mustFile(t, gardenTeams)); err != nil {
		t.Fatal(err)
	}
	before := teamsJSON(t, s)
	// Every node gets a spot and the project a frame, and they are kept.
	m := getMapOf(t, s, "Wall")
	at := map[string][2]float64{}
	for _, n := range m.Nodes {
		at[n.ID] = [2]float64{n.X, n.Y}
	}
	if len(m.Groups) != 1 || m.Groups[0].W == 0 || at["b2"] == at["c3"] {
		t.Fatalf("placed: %+v %+v", m.Groups, m.Nodes)
	}
	if again := getMapOf(t, s, "Wall"); again.Nodes[1].X != m.Nodes[1].X || again.Nodes[1].Y != m.Nodes[1].Y {
		t.Error("spots changed between two reads")
	}
	// A drag: only what moved.
	w := do(h, "PUT", "/v1/map/views/Wall", `{"zoom": 0.5, "center": {"x": 10, "y": 20}, "nodes": {"c3": {"x": 1500, "y": 900}}, "groups": {"Garden-App": {"x": -50, "y": -50, "w": 1200, "h": 700}}}`, nil)
	if w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	m = getMapOf(t, s, "Wall")
	for _, n := range m.Nodes {
		switch n.ID {
		case "c3":
			if n.X != 1500 || n.Y != 900 {
				t.Errorf("moved node: %+v", n)
			}
		case "b2":
			if n.X != at["b2"][0] || n.Y != at["b2"][1] {
				t.Errorf("a node that didn't move did: %+v", n)
			}
		}
	}
	// The zoom and centre came with no arrangement (a page from before an
	// upgrade): they don't stick, the moves do.
	if m.View.Zoom != 1 || m.View.Center.X != 0 || m.Groups[0].X != -50 || m.Groups[0].W != 1200 {
		t.Errorf("view %+v, groups %+v", m.View, m.Groups)
	}
	// With the arrangement the map showed, they stick.
	body := fmt.Sprintf(`{"zoom": 0.5, "center": {"x": 10, "y": 20}, "arranged": %d}`, m.View.Arranged)
	if w := do(h, "PUT", "/v1/map/views/Wall", body, nil); w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	if m = getMapOf(t, s, "Wall"); m.View.Zoom != 0.5 || m.View.Center.X != 10 || m.View.Arranged == 0 {
		t.Errorf("view after a zoom with its arrangement: %+v", m.View)
	}
	if teamsJSON(t, s) != before {
		t.Error("a drag changed the team file")
	}
	// Desk is its own layout.
	if d := getMapOf(t, s, "Desk"); d.View.Zoom != 1 {
		t.Errorf("desk: %+v", d.View)
	}
	for body, want := range map[string]string{
		`{"nodes": {"c3": {"x": 1e9, "y": 0}}}`: "off the map",
		`{"zoom": 20}`:                          "zoom",
		`{"parent": "a1"}`:                      "bad body",
		`not json`:                              "bad body",
	} {
		if w := do(h, "PUT", "/v1/map/views/Wall", body, nil); w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := do(h, "PUT", "/v1/map/views/a.b", `{}`, nil); w.Code != 400 {
		t.Errorf("bad view name: %d", w.Code)
	}
	// Scope: act moves nodes, view can't.
	dh := s.DeviceHandler()
	if c := do(dh, "PUT", "/v1/map/views/Wall", `{"nodes": {"b2": {"x": 0, "y": 0}}}`, map[string]string{"Device": "viewer"}).Code; c != 403 {
		t.Errorf("view moved a node: %d", c)
	}
	if c := do(dh, "PUT", "/v1/map/views/Wall", `{"nodes": {"b2": {"x": 0, "y": 0}}}`, map[string]string{"Device": "panel"}).Code; c != 204 {
		t.Errorf("act can't move a node: %d", c)
	}
	s.Views = nil
	if c := do(h, "PUT", "/v1/map/views/Wall", `{}`, nil).Code; c != 501 {
		t.Errorf("no views: %d", c)
	}
}

func teamsJSON(t *testing.T, s *Server) string {
	b, _ := json.Marshal(s.Teams.Get())
	return string(b)
}

func TestGetHierarchy(t *testing.T) {
	s, _, tok := newMCPServer(t)
	book, _ := teams.Open("")
	s.Teams = book
	s.Store.Team = func(agents []model.Agent) { teams.Place(book.Get(), agents) }
	s.Store.Add(&store.Entry{A: model.Agent{ID: "night1", Title: "Night shift", Status: model.Idle, Tool: "claude"}})
	if err := book.Set(teams.File{Version: 1, Root: "night1", ReportsTo: map[string]string{"busy": "night1", "ask": "busy"}}); err != nil {
		t.Fatal(err)
	}
	h := s.LocalHandler()
	_, out := rpc(h, "/mcp", tok["looker"], call("get_hierarchy", nil))
	text, isErr := toolText(t, out)
	// Agents the file doesn't name sit under the root.
	want := "lead night1 \"Night shift\" idle\n  a1 \"one\" idle\n  busy \"busy\" working\n    ask \"ask\" waiting"
	if isErr || !strings.HasPrefix(text, want) || !strings.Contains(text, "\n  ext \"elsewhere\" idle\n") || strings.Contains(text, "solo") {
		t.Errorf("get_hierarchy:\n%s", text)
	}
	_, out = rpc(h, "/mcp", tok["looker"], call("list_agents", nil))
	if text, _ = toolText(t, out); !strings.Contains(text, `"parent": "busy"`) {
		t.Errorf("list_agents has no parent: %s", text)
	}
}
