package teams

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// garden is a small team file: boss at the top, a garden team of three, and
// a researcher who reports to boss by hand.
func garden() File {
	return File{Version: 1, Root: "boss01",
		Teams:     []Team{{Name: "Garden app", Project: "garden-app", Lead: "lead01", Members: []string{"eng001", "des001"}}},
		ReportsTo: map[string]string{"res001": "boss01"}}
}

func TestCheck(t *testing.T) {
	if err := garden().Check(); err != nil {
		t.Fatalf("a good file: %v", err)
	}
	for _, c := range []struct {
		name string
		edit func(f *File)
		want string
	}{
		{"version", func(f *File) { f.Version = 2 }, "version"},
		{"bad id", func(f *File) { f.Teams[0].Members = append(f.Teams[0].Members, "Not An Id") }, "isn't an agent id"},
		{"bad root", func(f *File) { f.Root = "../x" }, "isn't an agent id"},
		{"no name", func(f *File) { f.Teams[0].Name = "" }, "no name"},
		{"two teams one name", func(f *File) { f.Teams = append(f.Teams, Team{Name: "Garden app", Lead: "lead02"}) }, "two teams"},
		{"lead is a member", func(f *File) { f.Teams[0].Members = append(f.Teams[0].Members, "lead01") }, "its lead and a member"},
		{"root reports", func(f *File) { f.ReportsTo["boss01"] = "res001" }, "can't report"},
		{"root is a member", func(f *File) { f.Teams[0].Members = append(f.Teams[0].Members, "boss01") }, "can't report"},
		{"two parents, two teams", func(f *File) {
			f.Teams = append(f.Teams, Team{Name: "Docs", Project: "docs", Lead: "lead02", Members: []string{"eng001"}})
		}, "two parents"},
		{"two parents, team and reportsTo", func(f *File) { f.ReportsTo["eng001"] = "res001" }, "two parents"},
		{"loop", func(f *File) {
			f.Root = ""
			f.ReportsTo = map[string]string{"aaa001": "bbb001", "bbb001": "ccc001", "ccc001": "aaa001"}
		}, "loop"},
		{"loop through a team", func(f *File) { f.ReportsTo["lead01"] = "eng001" }, "loop"},
		{"self", func(f *File) { f.ReportsTo["res001"] = "res001" }, "loop"},
	} {
		f := garden()
		c.edit(&f)
		err := f.Check()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", c.name, err, c.want)
		}
	}
	// The same parent twice (a team and reportsTo agreeing) is one parent.
	f := garden()
	f.ReportsTo["eng001"] = "lead01"
	if err := f.Check(); err != nil {
		t.Errorf("a team and reportsTo agreeing: %v", err)
	}
}

func TestParents(t *testing.T) {
	got, err := garden().Parents()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"eng001": "lead01", "des001": "lead01", "lead01": "boss01", "res001": "boss01"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parents: %v, want %v", got, want)
	}
	// reportsTo moves a lead away from the root.
	f := garden()
	f.ReportsTo["lead01"] = "res001"
	if got, _ := f.Parents(); got["lead01"] != "res001" {
		t.Errorf("a lead with reportsTo: parent %q", got["lead01"])
	}
	// No root: leads have no parent.
	f = garden()
	f.Root, f.ReportsTo = "", nil
	if got, _ := f.Parents(); got["lead01"] != "" {
		t.Errorf("no root: lead's parent %q", got["lead01"])
	}
}

func agent(id, project string, st model.Status) model.Agent {
	a := model.Agent{ID: id, Status: st}
	if project != "" {
		a.Project = &model.Project{ID: "p-" + project, Name: project}
	}
	return a
}

func TestPlace(t *testing.T) {
	agents := []model.Agent{
		agent("boss01", "", model.Idle),
		agent("lead01", "Garden-App", model.Running), // project names compare without case
		agent("eng001", "garden-app", model.Running),
		// des001 is gone
		agent("res001", "research", model.Idle),
		agent("new001", "garden-app", model.Idle), // in a teamed project, but not in the file
		agent("loose1", "tools", model.Idle),      // not in the file, no team for its project
		agent("bare01", "", model.Idle),           // no project at all
	}
	Place(garden(), agents)
	want := map[string]struct {
		parent, role string
		orphan       bool
	}{
		"boss01": {"", RoleLead, false},
		"lead01": {"boss01", RoleLead, false},
		"eng001": {"lead01", RoleMember, false},
		"res001": {"boss01", RoleMember, false},
		"new001": {"", RoleSolo, true},
		"loose1": {"", RoleSolo, false},
		"bare01": {"", RoleSolo, false},
	}
	for _, a := range agents {
		w := want[a.ID]
		if a.Parent != w.parent || a.Role != w.role || a.Orphan != w.orphan {
			t.Errorf("%s: parent %q role %q orphan %v, want %+v", a.ID, a.Parent, a.Role, a.Orphan, w)
		}
	}

	// The root leaves: the lead is an orphan, its member isn't; then the lead leaves too.
	agents = []model.Agent{agent("eng001", "garden-app", model.Running), agent("lead01", "garden-app", model.Running)}
	Place(garden(), agents)
	if agents[0].Orphan || agents[0].Parent != "lead01" {
		t.Errorf("member with its lead here: %+v", agents[0])
	}
	if !agents[1].Orphan {
		t.Errorf("lead whose root is gone isn't an orphan")
	}
	agents = []model.Agent{agent("eng001", "garden-app", model.Running)}
	Place(garden(), agents)
	if !agents[0].Orphan {
		t.Errorf("member whose lead is gone isn't an orphan")
	}
	// A lead with no root set has no parent and isn't an orphan.
	f := garden()
	f.Root = ""
	agents = []model.Agent{agent("lead01", "garden-app", model.Idle)}
	Place(f, agents)
	if agents[0].Orphan || agents[0].Role != RoleLead {
		t.Errorf("lead without a root: %+v", agents[0])
	}
	// An empty file: everyone solo, nobody an orphan.
	agents = []model.Agent{agent("eng001", "garden-app", model.Idle)}
	Place(Empty(), agents)
	if agents[0].Role != RoleSolo || agents[0].Orphan || agents[0].Parent != "" {
		t.Errorf("empty file: %+v", agents[0])
	}
}

func TestStuck(t *testing.T) {
	t0 := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC) // a fake clock: the test picks "now"
	at := func(st model.Status, since time.Duration) model.Agent {
		return model.Agent{ID: "a", Status: st, StatusSince: t0.Add(-since)}
	}
	for _, c := range []struct {
		a     model.Agent
		after time.Duration
		want  bool
	}{
		{at(model.Running, 29*time.Minute), DefaultStuckAfter, false},
		{at(model.Running, 30*time.Minute), DefaultStuckAfter, true},
		{at(model.Waiting, 2*time.Hour), DefaultStuckAfter, true},
		{at(model.Idle, 5*time.Hour), DefaultStuckAfter, false}, // a quiet idle agent is fine
		{at(model.Error, 5*time.Hour), DefaultStuckAfter, false},
		{at(model.Starting, 5*time.Hour), DefaultStuckAfter, false},
		{at(model.Running, 5*time.Hour), 0, false}, // off
		{at(model.Running, 10*time.Minute), 5 * time.Minute, true},
		{model.Agent{Status: model.Running}, DefaultStuckAfter, false}, // no status time yet
	} {
		if got := Stuck(c.a, t0, c.after); got != c.want {
			t.Errorf("%s for %v, after %v: stuck %v", c.a.Status, t0.Sub(c.a.StatusSince), c.after, got)
		}
	}
}

func TestBuildMap(t *testing.T) {
	agents := []model.Agent{
		agent("boss01", "", model.Idle),
		agent("lead01", "Garden app", model.Running),
		agent("eng001", "garden APP", model.Error),
		agent("tool01", "tools", model.Waiting),
	}
	f := garden()
	f.Teams[0].Project = "garden app"
	Place(f, agents)
	agents[1].Stuck = true
	m := BuildMap(f, agents, "Wall")
	if m.View.Name != "Wall" || m.View.Zoom != 1 {
		t.Errorf("view: %+v", m.View)
	}
	ids := []string{}
	for _, n := range m.Nodes {
		ids = append(ids, n.ID)
		if n.Gone != (n.ID == "des001" || n.ID == "res001") {
			t.Errorf("%s: gone %v", n.ID, n.Gone)
		}
	}
	// Live agents in the deck's order, then the gone ones the file names, sorted.
	if want := []string{"boss01", "lead01", "eng001", "tool01", "des001", "res001"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("nodes %v, want %v", ids, want)
	}
	wantLines := [][2]string{{"boss01", "lead01"}, {"lead01", "eng001"}, {"lead01", "des001"}, {"boss01", "res001"}}
	if !reflect.DeepEqual(m.Lines, wantLines) {
		t.Errorf("lines %v, want %v", m.Lines, wantLines)
	}
	// One group per project name, whatever its case; agents with no project in none.
	if len(m.Groups) != 2 || m.Groups[0].Project != "Garden app" || m.Groups[1].Project != "tools" {
		t.Errorf("groups: %+v", m.Groups)
	}
	if !reflect.DeepEqual(m.Problems, Problems{Stuck: []string{"lead01"}, Error: []string{"eng001"}, Orphan: []string{}}) {
		t.Errorf("problems: %+v", m.Problems)
	}
	if m.Traffic == nil || len(m.Traffic) != 0 {
		t.Errorf("traffic: %v", m.Traffic)
	}
}

// Agents not in the team file (solo) stay out of the problem lists when the
// file has a tree, and count like any other with an empty file.
func TestBuildMapUnassigned(t *testing.T) {
	mk := func() []model.Agent {
		return []model.Agent{
			agent("lead01", "garden-app", model.Error),
			agent("solo01", "tools", model.Error),
			agent("solo02", "garden-app", model.Running), // in a teamed project, no parent
		}
	}
	for _, c := range []struct {
		name string
		f    File
		want Problems
	}{
		{"root only", File{Version: 1, Root: "lead01"},
			Problems{Stuck: []string{"lead01"}, Error: []string{"lead01"}, Orphan: []string{}}},
		{"a team", File{Version: 1, Teams: []Team{{Name: "Garden", Project: "garden-app", Lead: "lead01"}}},
			Problems{Stuck: []string{"lead01"}, Error: []string{"lead01"}, Orphan: []string{}}},
		{"empty file", Empty(),
			Problems{Stuck: []string{"lead01", "solo01", "solo02"}, Error: []string{"lead01", "solo01"}, Orphan: []string{}}},
	} {
		agents := mk()
		Place(c.f, agents)
		for i := range agents {
			agents[i].Stuck = true
		}
		if c.name == "a team" && (agents[2].Role != RoleSolo || !agents[2].Orphan) {
			t.Fatalf("%s: solo02 role %q orphan %v, want a solo orphan", c.name, agents[2].Role, agents[2].Orphan)
		}
		if m := BuildMap(c.f, agents, "Desk"); !reflect.DeepEqual(m.Problems, c.want) {
			t.Errorf("%s: problems %+v, want %+v", c.name, m.Problems, c.want)
		}
	}
}

func TestValidView(t *testing.T) {
	for v, ok := range map[string]bool{"Desk": true, "Wall 2": true, "side_screen-1": true, "": false, " lead": false,
		"a/b": false, strings.Repeat("x", 41): false, strings.Repeat("x", 40): true} {
		if ValidView(v) != ok {
			t.Errorf("ValidView(%q) = %v", v, !ok)
		}
	}
}

func TestBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "teams.json")
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Get(); got.Version != 1 || len(got.Teams) != 0 || got.ReportsTo == nil {
		t.Errorf("a missing file is an empty one: %+v", got)
	}
	ch, stop := b.Subscribe()
	defer stop()
	bad := garden()
	bad.ReportsTo["lead01"] = "eng001"
	if err := b.Set(bad); err == nil {
		t.Fatal("a loop was saved")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused file was written: %v", err)
	}
	if err := b.Set(garden()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Error("a subscriber wasn't told about the change")
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	// It reads back the same; changing what Get returned changes nothing.
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := again.Get()
	if !reflect.DeepEqual(got, garden()) {
		t.Errorf("read back %+v", got)
	}
	got.Teams[0].Members[0] = "zzz999"
	if again.Get().Teams[0].Members[0] != "eng001" {
		t.Error("Get shares its lists with the book")
	}
	// A file broken by hand: an error, and the book starts empty.
	if err := os.WriteFile(path, []byte(`{"version": 1, "reportsTo": {"a1": "a1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := Open(path); err == nil || len(b.Get().ReportsTo) != 0 {
		t.Errorf("a file with a loop: %v, %+v", err, b.Get())
	}
}
