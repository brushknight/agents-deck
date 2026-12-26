package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

func TestRank(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1"}})
	s.Add(&sessions.Entry{A: model.Agent{ID: "b2"}})
	if r, ok := s.Rank("a1"); !ok || r != sessions.DefaultRank {
		t.Errorf("a new agent: %d %v", r, ok)
	}
	for _, bad := range []int{-1, 101} {
		if err := s.SetRank("a1", bad); err == nil {
			t.Errorf("rank %d: no error", bad)
		}
	}
	if err := s.SetRank("zz", 70); err != ErrNoAgent {
		t.Errorf("no such agent: %v", err)
	}
	if err := s.SetRank("a1", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRank("b2", 50); err != nil { // the default, set by hand: kept as set
		t.Fatal(err)
	}
	s.Flush()
	// Read back: a1 is 0 (not the default), b2 50, and a record from before
	// ranks reads as 50.
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"rank": 0`) {
		t.Errorf("rank 0 not saved:\n%s", raw)
	}
	old := strings.Replace(string(raw), `"rank": 50`, `"promptN": 0`, 1)
	os.WriteFile(path, []byte(old), 0o600)
	s2 := New(fileAt(path), "test", "0")
	s2.Load()
	if r, _ := s2.Rank("a1"); r != 0 {
		t.Errorf("a1 after a restart: %d", r)
	}
	if r, _ := s2.Rank("b2"); r != sessions.DefaultRank {
		t.Errorf("a record from before ranks: %d", r)
	}
	// A stopped agent keeps it; a removed one takes it along.
	s2.Update("a1", func(e *sessions.Entry) bool { e.A.Status = model.Exited; return true })
	if r, _ := s2.Rank("a1"); r != 0 {
		t.Errorf("stopped: %d", r)
	}
	s2.Remove("a1")
	if _, ok := s2.Rank("a1"); ok {
		t.Error("removed, still ranked")
	}
}

func TestSetProject(t *testing.T) {
	s := New(nil, "test", "0")
	garden := &model.Project{ID: "p01", Name: "Garden app"}
	pond := &model.Project{ID: "p02", Name: "Pond"}
	projects := func(m *deck.Model) {
		m.Projects = deck.ProjectFunc(func(cwd string) (*model.Project, string) {
			if cwd == "/garden" {
				return garden, cwd
			}
			return nil, ""
		})
		m.ProjectByID = deck.ProjectByIDFunc(func(id string) *model.Project {
			if id == "p02" {
				return pond
			}
			return nil
		})
	}
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Cwd: "/garden"}})
	project := func() string {
		a := snapshotOf(s, projects).Agents[0]
		if a.Project == nil {
			return "none " + a.ProjectFolder
		}
		return a.Project.Name + " " + a.ProjectFolder
	}
	if got := project(); got != "Garden app /garden" {
		t.Errorf("by its folder: %q", got)
	}
	p02, none, gone := "p02", "", "p99"
	for _, c := range []struct {
		set  *string
		want string
	}{{&p02, "Pond "}, {&none, "none "}, {&gone, "none "}, {nil, "Garden app /garden"}} {
		if err := s.SetProject("a1", c.set); err != nil {
			t.Fatal(err)
		}
		if got := project(); got != c.want {
			t.Errorf("set %v: %q, want %q", c.set, got, c.want)
		}
	}
	if err := s.SetProject("zz", &p02); err != ErrNoAgent {
		t.Errorf("no such agent: %v", err)
	}
}

func TestRemovedHook(t *testing.T) {
	s := New(nil, "test", "0")
	var told []string
	s.Removed = func(id string) {
		if _, ok := s.Get(id); ok {
			t.Errorf("%s told while still there", id)
		}
		told = append(told, id)
	}
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1"}})
	s.Add(&sessions.Entry{A: model.Agent{ID: "o1"}, External: true})
	s.Remove("a1")
	s.Remove("o1") // mirrored from another app: it went away, it wasn't removed
	s.Remove("zz")
	if strings.Join(told, " ") != "a1" {
		t.Errorf("told %v", told)
	}
}

// agents.json keeps a rank only once it is set, and then on the record, not
// in the agent's snapshot: a saved "rank": 0 would read as a rank of 0.
func TestSavedRecordRank(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "a1"}})
	s.Add(&sessions.Entry{A: model.Agent{ID: "b2", Title: "b2"}})
	if err := s.SetRank("b2", 0); err != nil {
		t.Fatal(err)
	}
	s.Flush()
	raw, _ := os.ReadFile(path)
	var recs []struct {
		Agent map[string]any
		Rank  *int
	}
	if err := json.Unmarshal(raw, &recs); err != nil || len(recs) != 2 {
		t.Fatalf("file: %v %s", err, raw)
	}
	for _, r := range recs {
		if _, ok := r.Agent["rank"]; ok {
			t.Errorf("%v: rank saved in the snapshot: %s", r.Agent["id"], raw)
		}
		switch r.Agent["id"] {
		case "a1":
			if r.Rank != nil {
				t.Errorf("a1: a rank saved though never set: %d", *r.Rank)
			}
		case "b2":
			if r.Rank == nil || *r.Rank != 0 {
				t.Errorf("b2: the rank set (0) not saved: %v", r.Rank)
			}
		}
	}
	l := New(fileAt(path), "test", "0")
	l.Load()
	if a, _ := l.Rank("a1"); a != sessions.DefaultRank {
		t.Errorf("a1 reloaded at %d", a)
	}
	if b, _ := l.Rank("b2"); b != 0 {
		t.Errorf("b2 reloaded at %d", b)
	}
}
