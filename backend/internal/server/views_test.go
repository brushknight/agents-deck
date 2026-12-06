package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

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

// The project filter of list_agents and get_hierarchy takes in the team
// file: a lead and a member whose folders are elsewhere are the team's
// project's. It picks only from what the token may see.
func TestMCPProjectFilter(t *testing.T) {
	s, _, tok := newMCPServer(t)
	book, _ := teams.Open("")
	s.Teams = book
	s.Store.Team = func(agents []model.Agent) { teams.Place(book.Get(), agents) }
	garden := &model.Project{ID: "p01", Name: "Garden app"}
	pond := &model.Project{ID: "p02", Name: "Pond"}
	s.Store.Project = func(cwd string) (*model.Project, string) {
		switch cwd {
		case "/garden":
			return garden, cwd
		case "/pond":
			return pond, cwd
		}
		return nil, ""
	}
	for _, a := range []model.Agent{
		{ID: "lead1", Title: "Garden lead", Cwd: "/pond"},
		{ID: "mem1", Title: "Garden helper", Cwd: "/elsewhere"},
		{ID: "own1", Title: "Garden design", Cwd: "/garden"},
		{ID: "keep1", Title: "Pond keeper", Cwd: "/pond"},
	} {
		a.Status, a.Tool = model.Idle, "claude"
		s.Store.Add(&store.Entry{A: a})
	}
	if err := book.Set(teams.File{Version: 1, Teams: []teams.Team{{Name: "Garden", Project: "garden app", Lead: "lead1", Members: []string{"mem1", "ghost1"}}}}); err != nil {
		t.Fatal(err)
	}
	h := s.LocalHandler()
	ids := func(text string) string {
		var out struct{ Agents []struct{ ID string } }
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("list_agents: %v: %s", err, text)
		}
		var got []string
		for _, a := range out.Agents {
			got = append(got, a.ID)
		}
		sort.Strings(got)
		return strings.Join(got, " ")
	}
	for project, want := range map[string]string{
		"GARDEN APP": "lead1 mem1 own1", // the team's lead and member, and the folder match; never ghost1, not on the deck
		"p01":        "lead1 mem1 own1",
		"Pond":       "keep1 lead1", // the lead's own folder project still counts
		"Orchard":    "",
	} {
		_, out := rpc(h, "/mcp", tok["looker"], call("list_agents", map[string]any{"project": project}))
		if text, isErr := toolText(t, out); isErr || ids(text) != want {
			t.Errorf("list_agents %s: %q, want %q", project, text, want)
		}
	}
	_, out := rpc(h, "/mcp", tok["looker"], call("get_hierarchy", map[string]any{"project": "garden app"}))
	text, _ := toolText(t, out)
	for _, id := range []string{"lead1", "mem1", "own1"} {
		if !strings.Contains(text, id+" ") {
			t.Errorf("get_hierarchy garden app has no %s:\n%s", id, text)
		}
	}
	if strings.Contains(text, "keep1") || strings.Contains(text, "ghost1") {
		t.Errorf("get_hierarchy garden app shows more than the project:\n%s", text)
	}
	_, out = rpc(h, "/mcp", tok["looker"], call("get_hierarchy", map[string]any{"project": "Orchard"}))
	if text, _ = toolText(t, out); text != "no agents\n" {
		t.Errorf("get_hierarchy unknown project: %q", text)
	}
	// The filter never widens the scope: a token that may not read the deck
	// gets nothing, project or not.
	for _, name := range []string{"list_agents", "get_hierarchy"} {
		w := do(h, "POST", "/mcp", call(name, map[string]any{"project": "garden app"}),
			map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + tok["old"]})
		if w.Code != 401 || strings.Contains(w.Body.String(), "lead1") {
			t.Errorf("%s with a revoked token: %d %s", name, w.Code, w.Body)
		}
	}
}

// TestMapBeforeTeams: a map read before the team file is known (it didn't
// read) saves nothing, so the upgrade to a new arrangement never runs on a
// flat tree; the first read after the team file is saved upgrades the view
// and keeps a drag that is still good.
func TestMapBeforeTeams(t *testing.T) {
	dir := t.TempDir()
	teamsPath, viewsPath := filepath.Join(dir, "teams.json"), filepath.Join(dir, "map-views.json")
	if err := os.WriteFile(teamsPath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := `{"version": 1, "views": {"Desk": {"zoom": 0.5, "center": {"x": 0, "y": 0}, "arranged": 9,
  "nodes": {"e5": {"x": 2004, "y": 516, "at": "2026-01-02T03:04:05Z", "hand": true}}, "groups": {}}}}
`
	if err := os.WriteFile(viewsPath, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	s := teamServer(t)
	book, err := teams.Open(teamsPath)
	if err == nil || book.Known() {
		t.Fatalf("a broken team file: err %v, known %v", err, book.Known())
	}
	s.Teams = book
	s.Store.Team = func(agents []model.Agent) { teams.Place(book.Get(), agents) }
	if s.Views, err = teams.OpenViews(viewsPath); err != nil {
		t.Fatal(err)
	}
	h := s.UnixHandler(nil)
	for _, path := range []string{"/v1/map?view=Desk", "/v1/map?view=Desk&open=1"} {
		if w := do(h, "GET", path, "", nil); w.Code != 200 {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
		}
		if raw, _ := os.ReadFile(viewsPath); string(raw) != saved {
			t.Fatalf("GET %s before the team file wrote the views:\n%s", path, raw)
		}
	}
	// Tidy up before the team file: saved, but the view isn't upgraded yet.
	if w := do(h, "PUT", "/v1/map/views/Desk", `{"arrange": true}`, nil); w.Code != 204 {
		t.Fatalf("Tidy up: %d %s", w.Code, w.Body)
	}
	if l := s.Views.Get("Desk"); l.Arranged != 9 || !l.Nodes["e5"].Hand {
		t.Fatalf("Tidy up before the team file: arranged %d, e5 %+v", l.Arranged, l.Nodes["e5"])
	}
	do(h, "GET", "/v1/map?view=Desk", "", nil)
	if l := s.Views.Get("Desk"); l.Arranged != 9 {
		t.Fatalf("a read after Tidy up, before the team file: arranged %d", l.Arranged)
	}
	if w := do(h, "PUT", "/v1/teams", gardenTeams, nil); w.Code != 204 {
		t.Fatalf("PUT /v1/teams: %d %s", w.Code, w.Body)
	}
	var m teams.Map
	w := do(h, "GET", "/v1/map?view=Desk&open=1", "", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("map: %d %s", w.Code, w.Body)
	}
	if m.View.Arranged != 10 {
		t.Errorf("arranged %d after the team file, want 10", m.View.Arranged)
	}
	for _, n := range m.Nodes {
		if n.ID == "e5" && (n.X != 2004 || n.Y != 516) {
			t.Errorf("e5 at %g, %g: its drag to 2004, 516 went", n.X, n.Y)
		}
	}
	if l := s.Views.Get("Desk"); l.Arranged != 10 || !l.Nodes["e5"].Hand {
		t.Errorf("saved: arranged %d, e5 %+v", l.Arranged, l.Nodes["e5"])
	}
}

// TestMapPrunesGone: a spot moved by hand outlasts its agent. Once the deck
// has its full agent list (DeckSettled), the map's opening read forgets the
// spot of an agent gone from the deck and the team file only when it was
// last moved more than 30 days ago; live reads forget nothing. d4, named in
// the team file but not on the deck, keeps its spot.
func TestMapPrunesGone(t *testing.T) {
	s := viewServer(t)
	h := s.UnixHandler(nil)
	if w := do(h, "PUT", "/v1/teams", gardenTeams, nil); w.Code != 204 {
		t.Fatalf("PUT /v1/teams: %d %s", w.Code, w.Body)
	}
	getMapOf(t, s, "Desk")
	if w := do(h, "PUT", "/v1/map/views/Desk", `{"nodes": {"d4": {"x": 2004, "y": 516}, "zz9": {"x": 2244, "y": 516}}}`, nil); w.Code != 204 {
		t.Fatalf("PUT views: %d %s", w.Code, w.Body)
	}
	getMapOf(t, s, "Desk")
	if l := s.Views.Get("Desk"); !l.Nodes["zz9"].Hand {
		t.Fatalf("zz9's spot went before the deck had its agent list")
	}
	// A drag 31 days ago, of another agent gone from the deck.
	if err := s.Views.Apply("Desk", teams.Move{Nodes: map[string]teams.Point{"zz8": {X: 2484, Y: 516}}}, time.Now().Add(-31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	settled := false
	s.DeckSettled = func() bool { return settled }
	getMapOf(t, s, "Desk&open=1")
	if _, ok := s.Views.Get("Desk").Nodes["zz8"]; !ok {
		t.Fatalf("zz8's spot went before the deck settled")
	}
	settled = true
	// Live reads never forget a spot.
	getMapOf(t, s, "Desk")
	for _, id := range []string{"zz8", "zz9", "d4"} {
		if _, ok := s.Views.Get("Desk").Nodes[id]; !ok {
			t.Errorf("a live read dropped %s's spot", id)
		}
	}
	// Opening the map forgets only the hand spot last moved over 30 days ago.
	getMapOf(t, s, "Desk&open=1")
	l := s.Views.Get("Desk")
	if _, ok := l.Nodes["zz8"]; ok {
		t.Errorf("zz8 (gone, moved 31 days ago) kept its spot")
	}
	if !l.Nodes["zz9"].Hand {
		t.Errorf("zz9 (gone, moved just now) lost its spot")
	}
	if !l.Nodes["d4"].Hand {
		t.Errorf("d4 (still in the team file) lost its spot")
	}
}
