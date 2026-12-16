package server

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// linksDeck: lead (80), mid (60), low1 and low2 (50, the default), peer
// (60) and top (90).
func linksDeck(t *testing.T) *Server {
	t.Helper()
	s, _ := newTestServer()
	s.Links, _ = links.Open("")
	for id, rank := range map[string]int{"lead": 80, "mid": 60, "low1": -1, "low2": -1, "peer": 60, "top": 90} {
		s.Store.Add(&sessions.Entry{A: model.Agent{ID: id, Status: model.Idle}})
		if rank >= 0 {
			if err := s.Store.SetRank(id, rank); err != nil {
				t.Fatal(err)
			}
		}
	}
	return s
}

func as(s *Server, who, method, path, body string) (int, string) {
	code, out := asDevice(s, devices.Device{Name: who, Scope: access.Admin}, method, path, []byte(body))
	return code, string(out)
}

func TestLinksAPI(t *testing.T) {
	s := linksDeck(t)
	if code, out := as(s, "local", "GET", "/v1/links", ""); code != 200 || out != "{\"links\":[]}\n" {
		t.Fatalf("none: %d %s", code, out)
	}
	for _, c := range []struct {
		method, path string
		code         int
	}{
		{"PUT", "/v1/links/mid/lead", 204},
		{"PUT", "/v1/links/lead/mid", 204}, // there already
		{"PUT", "/v1/links/low1/mid", 204},
		{"PUT", "/v1/links/low1/low1", 400},
		{"PUT", "/v1/links/low1/nobody", 404},
		{"DELETE", "/v1/links/low1/mid", 204},
		{"DELETE", "/v1/links/low1/mid", 404},
	} {
		if code, out := as(s, "local", c.method, c.path, ""); code != c.code {
			t.Errorf("%s %s: %d %s, want %d", c.method, c.path, code, out, c.code)
		}
	}
	_, out := as(s, "web", "GET", "/v1/links", "")
	var got struct{ Links [][2]string }
	json.Unmarshal([]byte(out), &got)
	if fmt.Sprint(got.Links) != "[[lead mid]]" {
		t.Errorf("links: %s", out)
	}
	// Changing them needs admin; reading, view.
	if code, _ := asDevice(s, devices.Device{Name: "panel", Scope: access.Act}, "PUT", "/v1/links/low1/low2", nil); code != 403 {
		t.Errorf("act scope: %d", code)
	}
	if code, _ := asDevice(s, devices.Device{Name: "viewer", Scope: access.View}, "GET", "/v1/links", nil); code != 200 {
		t.Errorf("view scope reads: %d", code)
	}
	// Removing an agent removes its links (main wires Store.Removed).
	s.Store.Removed = func(id string) { s.Links.Drop(id) }
	s.Store.Remove("mid")
	if len(s.Links.All()) != 0 {
		t.Errorf("after removing mid: %v", s.Links.All())
	}
}

// The edit rule for an agent calling over MCP.
func TestLinksEditRule(t *testing.T) {
	s := linksDeck(t)
	for _, c := range []struct {
		who, method, path, body string
		code                    int
	}{
		// Links: both ends below it, or itself on one end.
		{"mcp:main/mid", "PUT", "/v1/links/low1/low2", "", 204},
		{"mcp:main/mid", "PUT", "/v1/links/low1/peer", "", 403}, // peer ranks the same
		{"mcp:main/mid", "PUT", "/v1/links/low1/lead", "", 403},
		{"mcp:main/mid", "PUT", "/v1/links/mid/top", "", 204}, // itself under anyone
		{"mcp:main/mid", "PUT", "/v1/links/mid/low1", "", 204},
		{"mcp:main/low1", "DELETE", "/v1/links/low1/low2", "", 204}, // its own link
		{"mcp:main/peer", "DELETE", "/v1/links/mid/top", "", 403},
		{"mcp:main", "PUT", "/v1/links/low1/low2", "", 403}, // can't tell which agent
		{"mcp:main/ghost", "PUT", "/v1/links/low1/low2", "", 403},
		// Rank: lower its own; others below it, and keep them below.
		{"mcp:main/mid", "PUT", "/v1/agents/mid/rank", `{"rank": 55}`, 204},
		{"mcp:main/mid", "PUT", "/v1/agents/mid/rank", `{"rank": 70}`, 403},
		{"mcp:main/lead", "PUT", "/v1/agents/mid/rank", `{"rank": 79}`, 204},
		{"mcp:main/lead", "PUT", "/v1/agents/mid/rank", `{"rank": 80}`, 403},
		{"mcp:main/lead", "PUT", "/v1/agents/top/rank", `{"rank": 10}`, 403},
		{"mcp:main", "PUT", "/v1/agents/low1/rank", `{"rank": 10}`, 403},
		{"mcp:main/lead", "PUT", "/v1/agents/low1/rank", `{"rank": 101}`, 400},
		{"mcp:main/lead", "PUT", "/v1/agents/nobody/rank", `{"rank": 1}`, 404},
		{"local", "PUT", "/v1/agents/low1/rank", `{"rank": 100}`, 204}, // the page and agentctl: anything
		{"boss", "PUT", "/v1/agents/low1/rank", `{"rank": 0}`, 204},
		// Project: itself, or below it.
		{"mcp:main/low2", "PUT", "/v1/agents/low2/project", `{"project": ""}`, 204},
		{"mcp:main/low2", "PUT", "/v1/agents/top/project", `{"project": ""}`, 403},
		{"mcp:main/top", "PUT", "/v1/agents/low2/project", `{"project": null}`, 204},
		{"mcp:main", "PUT", "/v1/agents/low2/project", `{"project": ""}`, 403},
	} {
		if code, out := as(s, c.who, c.method, c.path, c.body); code != c.code {
			t.Errorf("%s: %s %s %s: %d %s, want %d", c.who, c.method, c.path, c.body, code, out, c.code)
		}
	}
	if r, _ := s.Store.Rank("mid"); r != 79 {
		t.Errorf("mid's rank: %d", r)
	}
	if fmt.Sprint(s.Links.All()) != "[[low1 mid] [mid top]]" {
		t.Errorf("links: %v", s.Links.All())
	}
}

type fakeProjectBook struct{ controller.ProjectBook }

func (fakeProjectBook) ListProjects() []controller.ProjectInfo {
	return []controller.ProjectInfo{{ID: "p01", Name: "Garden app"}, {ID: "p02", Name: "Pond"}}
}

func TestSetProjectAPI(t *testing.T) {
	s := linksDeck(t)
	s.Projects = fakeProjectBook{}
	s.DeckModel().ProjectByID = readdeck.ProjectByIDFunc(func(id string) *model.Project {
		for _, p := range (fakeProjectBook{}).ListProjects() {
			if p.ID == id {
				return &model.Project{ID: p.ID, Name: p.Name}
			}
		}
		return nil
	})
	project := func() string {
		e, _ := s.Store.Get("low1")
		return fmt.Sprint(e.ProjectSet, " ", e.ProjectID)
	}
	for _, c := range []struct {
		body string
		code int
		want string
	}{
		{`{"project": "pond"}`, 204, "true p02"},
		{`{"project": "p01"}`, 204, "true p01"},
		{`{"project": ""}`, 204, "true "},
		{`{"project": null}`, 204, "false "},
		{`{"project": "Lake"}`, 400, "false "},
		{`{}`, 400, "false "},
	} {
		if code, out := as(s, "local", "PUT", "/v1/agents/low1/project", c.body); code != c.code || project() != c.want {
			t.Errorf("%s: %d %s, project %q, want %d %q", c.body, code, out, project(), c.code, c.want)
		}
	}
	s.Store.SetProject("low1", ptr("p02"))
	for _, a := range s.DeckModel().Snapshot().Agents {
		if a.ID == "low1" && (a.Project == nil || a.Project.Name != "Pond" || a.Rank != sessions.DefaultRank) {
			t.Errorf("on the state: %+v %d", a.Project, a.Rank)
		}
	}
}

func ptr(s string) *string { return &s }

func TestNeedLinks(t *testing.T) {
	s, _ := newTestServer()
	for path, want := range map[string]access.Scope{
		"/v1/links/a1/b2":         access.Admin,
		"/v1/agents/a1/rank":      access.Admin,
		"/v1/agents/a1/project":   access.Admin,
		"/v1/agents/a1/interrupt": access.Admin, // there is no PUT interrupt: a change no route serves needs admin
	} {
		if got := s.Need("PUT", path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
}
