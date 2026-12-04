package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/teams"
)

const gardenTeams = `{"version": 1, "root": "a1", "teams": [{"name": "Garden app", "project": "garden-app", "lead": "b2", "members": ["c3", "d4"]}], "reportsTo": {}}`

// teamServer is newTestServer with a team book, placed the way the daemon
// wires it, and three more agents in the garden-app project.
func teamServer(t *testing.T) *Server {
	t.Helper()
	s, _ := newTestServer()
	book, err := teams.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s.Teams = book
	s.Store.Team = func(agents []model.Agent) { teams.Place(book.Get(), agents) }
	garden := &model.Project{ID: "p01", Name: "garden-app"}
	s.Store.Project = func(cwd string) (*model.Project, string) {
		if cwd == "/garden" {
			return garden, cwd
		}
		return nil, ""
	}
	for _, id := range []string{"b2", "c3", "e5"} {
		s.Store.Add(&store.Entry{A: model.Agent{ID: id, Title: id, Status: model.Idle, Cwd: "/garden"}})
	}
	return s
}

func TestTeamsAPI(t *testing.T) {
	s := teamServer(t)
	h := s.UnixHandler(nil)
	if w := do(h, "GET", "/v1/teams", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"version":1`) {
		t.Fatalf("empty team file: %d %s", w.Code, w.Body)
	}
	for body, want := range map[string]string{
		`not json`:                      "body must be the team file",
		`{"version": 1, "extra": true}`: "body must be the team file",
		`{"version": 1, "reportsTo": {"a1": "b2", "b2": "a1"}}`:                                                                     "loop",
		`{"version": 1, "teams": [{"name": "x", "lead": "a1", "members": ["c3"]}, {"name": "y", "lead": "b2", "members": ["c3"]}]}`: "two parents",
	} {
		w := do(h, "PUT", "/v1/teams", body, nil)
		if w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("PUT %s: %d %s, want 400 with %q", body, w.Code, w.Body, want)
		}
	}
	if w := do(h, "PUT", "/v1/teams", gardenTeams, nil); w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	var st model.State
	_ = json.Unmarshal(do(h, "GET", "/v1/state", "", nil).Body.Bytes(), &st)
	got := map[string]model.Agent{}
	for _, a := range st.Agents {
		got[a.ID] = a
	}
	if a := got["a1"]; a.Role != "lead" || a.Parent != "" {
		t.Errorf("root: %+v", a)
	}
	if a := got["b2"]; a.Role != "lead" || a.Parent != "a1" || a.Orphan {
		t.Errorf("lead: role %q parent %q orphan %v", a.Role, a.Parent, a.Orphan)
	}
	if a := got["c3"]; a.Role != "member" || a.Parent != "b2" || a.Orphan {
		t.Errorf("member: role %q parent %q orphan %v", a.Role, a.Parent, a.Orphan)
	}
	if a := got["e5"]; a.Role != "member" || a.Parent != "a1" || a.Orphan {
		t.Errorf("not in the file: role %q parent %q orphan %v, want a member of the root", a.Role, a.Parent, a.Orphan)
	}

	var m teams.Map
	w := do(h, "GET", "/v1/map?view=Wall", "", nil)
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || w.Code != 200 {
		t.Fatalf("map: %d %s", w.Code, w.Body)
	}
	if m.View.Name != "Wall" || len(m.Groups) != 1 || m.Groups[0].Project != "garden-app" {
		t.Errorf("map view and groups: %+v %+v", m.View, m.Groups)
	}
	// d4 is in the file but not on the deck: no node, no line.
	for _, n := range m.Nodes {
		if n.ID == "d4" {
			t.Errorf("a node for an agent not on the deck: %+v", n)
		}
	}
	for _, l := range m.Lines {
		if l[1] == "d4" {
			t.Errorf("a line to an agent not on the deck: %v", l)
		}
	}
	// e5 isn't in the file: the root has a line to it.
	if len(m.Lines) != 3 || m.Lines[2] != [2]string{"a1", "e5"} || len(m.Problems.Orphan) != 0 {
		t.Errorf("lines %v, problems %+v", m.Lines, m.Problems)
	}
	if w := do(h, "GET", "/v1/map?view=../x", "", nil); w.Code != 400 {
		t.Errorf("bad view name: %d", w.Code)
	}
	if w := do(h, "GET", "/v1/map", "", nil); !strings.Contains(w.Body.String(), `"name":"Desk"`) {
		t.Errorf("default view: %s", w.Body)
	}
}

func TestTeamsScope(t *testing.T) {
	s := teamServer(t)
	h := s.DeviceHandler()
	if c := do(h, "GET", "/v1/teams", "", map[string]string{"Device": "viewer"}).Code; c != 200 {
		t.Errorf("view reads the team file: %d", c)
	}
	if c := do(h, "GET", "/v1/map", "", map[string]string{"Device": "viewer"}).Code; c != 200 {
		t.Errorf("view reads the map: %d", c)
	}
	if c := do(h, "PUT", "/v1/teams", gardenTeams, map[string]string{"Device": "panel"}).Code; c != 403 {
		t.Errorf("act changes the team file: %d", c)
	}
	if c := do(h, "PUT", "/v1/teams", gardenTeams, map[string]string{"Device": "boss"}).Code; c != 204 {
		t.Errorf("admin can't change the team file: %d", c)
	}
	s.Teams = nil
	if c := do(s.UnixHandler(nil), "PUT", "/v1/teams", gardenTeams, nil).Code; c != 501 {
		t.Errorf("no team book: %d", c)
	}
}

func TestMapEvent(t *testing.T) {
	s := viewServer(t)
	ts := httptest.NewServer(s.UnixHandler(nil))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/events?view=Wall", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	next := func() (event, data string) {
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				return event, strings.TrimPrefix(line, "data: ")
			}
		}
		t.Fatalf("stream ended: %v", sc.Err())
		return
	}
	if e, _ := next(); e != "state" {
		t.Fatalf("first event %q", e)
	}
	if err := s.Teams.Set(mustFile(t, gardenTeams)); err != nil {
		t.Fatal(err)
	}
	for {
		e, data := next()
		if e != "map" {
			continue
		}
		var m teams.Map
		if err := json.Unmarshal([]byte(data), &m); err != nil || m.View.Name != "Wall" || len(m.Lines) != 3 {
			t.Fatalf("map event: %v %s", err, data)
		}
		break
	}
	// A drag sends the map again, with the node where it was dropped.
	if w := do(s.UnixHandler(nil), "PUT", "/v1/map/views/Wall", `{"nodes": {"c3": {"x": 4332, "y": 12}}}`, nil); w.Code != 204 {
		t.Fatalf("PUT view: %d %s", w.Code, w.Body)
	}
	for {
		e, data := next()
		if e == "map" && strings.Contains(data, `"x":4332`) {
			return
		}
	}
}

func mustFile(t *testing.T, raw string) teams.File {
	t.Helper()
	var f teams.File
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		t.Fatal(err)
	}
	return f
}
