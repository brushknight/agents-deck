package project

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// fakeRepo keeps the list in memory, as the repository would: each Edit
// works on a copy and keeps what fn returns, and counts the writes.
type fakeRepo struct {
	mu     sync.Mutex
	list   []project.Project
	writes int
	fail   error // the next write fails
}

func newFakeRepo() *fakeRepo { return &fakeRepo{list: []project.Project{}} }

func clone(list []project.Project) []project.Project {
	out := make([]project.Project, len(list))
	for i, p := range list {
		p.Folders = slices.Clone(p.Folders)
		p.Path, p.Paths = "", nil
		out[i] = p
	}
	return out
}

func (r *fakeRepo) List() []project.Project {
	r.mu.Lock()
	defer r.mu.Unlock()
	return clone(r.list)
}

func (r *fakeRepo) Edit(fn func([]project.Project) ([]project.Project, error)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, err := fn(clone(r.list))
	if err != nil {
		return err
	}
	if r.fail != nil {
		return r.fail
	}
	r.list, r.writes = clone(list), r.writes+1
	return nil
}

// fakeMachine has a home folder, the folders listed and the accounts
// listed; nothing else exists.
type fakeMachine struct {
	home     string
	dirs     map[string]bool
	accounts map[string]bool
}

func newFakeMachine(dirs ...string) *fakeMachine {
	m := &fakeMachine{home: "/home/sam", dirs: map[string]bool{}, accounts: map[string]bool{"work": true}}
	for _, d := range dirs {
		m.dirs[d] = true
	}
	return m
}

func (m *fakeMachine) Expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return filepath.Join(m.home, strings.TrimPrefix(p, "~"))
	}
	return p
}
func (m *fakeMachine) IsDir(p string) bool         { return m.dirs[filepath.Clean(p)] }
func (m *fakeMachine) HasAccount(name string) bool { return m.accounts[name] }

// fakeStarter records the agents it was asked to start and the prompts sent.
type fakeStarter struct {
	mu       sync.Mutex
	created  []controller.CreateOpts
	waited   []string
	prompted map[string]string
	fail     error
}

func (f *fakeStarter) Create(o controller.CreateOpts) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return "", f.fail
	}
	f.created = append(f.created, o)
	return fmt.Sprintf("a%d", len(f.created)), nil
}
func (f *fakeStarter) WaitReady(id string, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waited = append(f.waited, fmt.Sprintf("%s %s", id, timeout))
	return nil
}
func (f *fakeStarter) Prompt(id, text string, interrupt bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.prompted == nil {
		f.prompted = map[string]string{}
	}
	f.prompted[id] = fmt.Sprintf("%s interrupt=%v", text, interrupt)
	return nil
}

const (
	app   = "/work/harbor/app"
	web   = "/work/harbor/web"
	quay  = "/work/quay"
	inner = "/work/harbor/app/ios"
)

// newTestBook is a book over an empty list on a machine with the folders
// above (and ~/notes), the account "work", and no starter.
func newTestBook() (*Book, *fakeRepo, *fakeStarter) {
	repo, st := newFakeRepo(), &fakeStarter{}
	return NewBook(repo, newFakeMachine(app, web, quay, inner, "/home/sam/notes"), nil), repo, st
}

// errCode is a refusal's status (0: no refusal of the project rules).
func errCode(err error) int {
	var e *project.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}

// Every refusal of a new project: its status and the sentence the page
// and MCP show, and nothing written.
func TestBookAddRefusals(t *testing.T) {
	b, repo, _ := newTestBook()
	if _, err := b.Add(project.Project{Name: "harbor", Folders: []string{app, web}}); err != nil {
		t.Fatal(err)
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("/work/many/%d", i)
	}
	for _, c := range []struct {
		p    project.Project
		code int
		msg  string
	}{
		{project.Project{Name: " ", Folders: []string{quay}}, 400, "give the project a name"},
		{project.Project{Name: strings.Repeat("é", 41), Folders: []string{quay}}, 400, "a project's name is at most 40 characters"},
		{project.Project{Name: `a\b`, Folders: []string{quay}}, 400, "a project's name can't have a slash or a line break"},
		{project.Project{Name: "a\tb", Folders: []string{quay}}, 400, "a project's name can't have a slash or a line break"},
		{project.Project{Name: "quay", Folders: []string{" ", ""}}, 400, "give the project's folder"},
		{project.Project{Name: "quay", Folders: many}, 400, "a project has at most 20 folders"},
		{project.Project{Name: "quay", Folders: []string{"work/quay"}}, 400, `give the folder as a full path (or ~/…): "work/quay"`},
		{project.Project{Name: "quay", Folders: []string{"/work/gone"}}, 400, "there is no folder /work/gone on this computer"},
		{project.Project{Name: "quay", Folders: []string{quay}, Tool: "vim"}, 400, "tool must be one of claude, codex, shell"},
		{project.Project{Name: "quay", Folders: []string{quay}, Account: "nobody"}, 400, "no Claude account called nobody"},
		{project.Project{Name: "quay", Folders: []string{quay}, Tool: "codex", Account: "work"}, 400, "an account is for Claude Code: pick claude as the tool, or no account"},
		{project.Project{Name: "quay", Folders: []string{quay}, Hat: &project.Hat{Shape: "fez"}}, 400, `unknown hat "fez"`},
		{project.Project{Name: "quay", Folders: []string{quay}, Hat: &project.Hat{Shape: "beret", Color: "orange"}}, 400, "orange"},
		{project.Project{Name: "HARBOR", Folders: []string{quay}}, 409, "there is a project called HARBOR already"},
		{project.Project{Name: "quay", Folders: []string{quay, web + "/"}}, 409, web + " is a folder of harbor already: a folder belongs to one project"},
	} {
		_, err := b.Add(c.p)
		if errCode(err) != c.code || err == nil || !strings.HasPrefix(err.Error(), c.msg) && !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%+v: %v (%d), want %d %q", c.p, err, errCode(err), c.code, c.msg)
		}
	}
	if repo.writes != 1 {
		t.Errorf("a refused project was written: %d writes", repo.writes)
	}
	// The name is checked against the ids too.
	id := b.List()[0].ID
	if _, err := b.Add(project.Project{Name: id, Folders: []string{quay}}); errCode(err) != 409 {
		t.Errorf("a name that is another's id: %v", err)
	}
}

// A new project: trimmed, repeated folders dropped (~/ and the full path
// are one folder), an empty hat is none, an id, and its folders in full.
func TestBookAdd(t *testing.T) {
	b, repo, _ := newTestBook()
	p, err := b.Add(project.Project{Name: " notes ", Folders: []string{" ~/notes ", "/home/sam/notes/", "", inner},
		Hat: &project.Hat{}, ID: "pforged00", Path: "/x", Paths: []string{"/x"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "notes" || !reflect.DeepEqual(p.Folders, []string{"~/notes", inner}) || p.Folder != "~/notes" || p.Hat != nil {
		t.Errorf("cleaned: %+v", p)
	}
	if p.Path != "/home/sam/notes" || !reflect.DeepEqual(p.Paths, []string{"/home/sam/notes", inner}) {
		t.Errorf("paths: %q %q", p.Path, p.Paths)
	}
	if len(p.ID) != 9 || p.ID[0] != 'p' || p.ID == "pforged00" || strings.Trim(p.ID[1:], "0123456789abcdef") != "" {
		t.Errorf("id: %q", p.ID)
	}
	kept := repo.List()
	if len(kept) != 1 || kept[0].ID != p.ID || kept[0].Path != "" || kept[0].Folders[0] != "~/notes" {
		t.Errorf("kept: %+v", kept)
	}
	// A folder inside another project's is fine; the same folder isn't.
	if _, err := b.Add(project.Project{Name: "app", Folders: []string{app}, Hat: &project.Hat{Shape: "beret", Color: "teal"}}); err != nil {
		t.Errorf("a folder holding another project's: %v", err)
	}
	if got := b.List()[1]; got.Hat == nil || *got.Hat != (project.Hat{Shape: "beret", Color: "teal"}) || got.Paths[0] != app {
		t.Errorf("listed: %+v", got)
	}
	repo.fail = errors.New("disk full")
	if _, err := b.Add(project.Project{Name: "quay", Folders: []string{quay}}); err == nil || err.Error() != "disk full" || errCode(err) != 0 {
		t.Errorf("a write that failed: %v", err)
	}
}

// At most 200 projects.
func TestBookAddFull(t *testing.T) {
	b, repo, _ := newTestBook()
	for i := range project.Max {
		repo.list = append(repo.list, project.Project{ID: fmt.Sprintf("p%08x", i), Name: fmt.Sprint("n", i), Folders: []string{fmt.Sprint("/work/n", i)}})
	}
	if _, err := b.Add(project.Project{Name: "quay", Folders: []string{quay}}); errCode(err) != 400 || err.Error() != "at most 200 projects" {
		t.Errorf("the 201st: %v", err)
	}
	// The name and folder clashes come first.
	if _, err := b.Add(project.Project{Name: "n3", Folders: []string{quay}}); errCode(err) != 409 {
		t.Errorf("a clash on a full list: %v", err)
	}
}

// An edit gets a copy, is checked like a new project, keeps the id, and
// writes nothing when refused.
func TestBookEdit(t *testing.T) {
	b, repo, _ := newTestBook()
	h, _ := b.Add(project.Project{Name: "harbor", Folders: []string{app}, Hat: &project.Hat{Shape: "cap", Color: "blue"}})
	q, _ := b.Add(project.Project{Name: "quay", Folders: []string{quay}})
	writes := repo.writes
	for _, c := range []struct {
		name string
		edit func(*project.Project) error
		code int
		msg  string
	}{
		{"nope", func(*project.Project) error { return nil }, 404, "no project called nope"},
		{"harbor", func(p *project.Project) error { p.Name = "QUAY"; return nil }, 409, "there is a project called QUAY already"},
		{"harbor", func(p *project.Project) error { p.Name = q.ID; return nil }, 409, "there is a project called " + q.ID + " already"},
		{"harbor", func(p *project.Project) error { p.Folders = append(p.Folders, quay); return nil }, 409, quay + " is a folder of quay already: a folder belongs to one project"},
		{"harbor", func(p *project.Project) error { p.Folders, p.Folder = nil, ""; return nil }, 400, "give the project's folder"},
		{"harbor", func(p *project.Project) error { p.Folders[0] = web; return errors.New("stop") }, 0, "stop"},
	} {
		if _, err := b.Edit(c.name, c.edit); err == nil || errCode(err) != c.code || err.Error() != c.msg {
			t.Errorf("%s: %v (%d), want %d %q", c.name, err, errCode(err), c.code, c.msg)
		}
	}
	if repo.writes != writes || !reflect.DeepEqual(repo.List()[0].Folders, []string{app}) {
		t.Errorf("a refused edit changed the list: %d writes, %+v", repo.writes-writes, repo.List()[0])
	}
	// By id, a new name in other case, a forged id: the same id, the hat kept.
	e, err := b.Edit(h.ID, func(p *project.Project) error {
		p.Name, p.ID, p.Folders = "Harbour", "pforged00", append(p.Folders, web)
		return nil
	})
	if err != nil || e.ID != h.ID || e.Name != "Harbour" || e.Hat == nil || e.Hat.Shape != "cap" || !reflect.DeepEqual(e.Paths, []string{app, web}) {
		t.Fatalf("edit: %+v %v", e, err)
	}
	if got := repo.List(); got[0].ID != h.ID || got[0].Name != "Harbour" || got[1].ID != q.ID {
		t.Errorf("kept: %+v", got)
	}
	// Its own name and folders are its own.
	if _, err := b.Edit("harbour", func(p *project.Project) error { p.Name = "HARBOUR"; return nil }); err != nil {
		t.Errorf("save as it is: %v", err)
	}
}

// A projects.json from before one owner per folder: two projects list the
// same folder, and saving either keeps refusing it until one lets go.
func TestBookEditLegacyDuplicates(t *testing.T) {
	b, repo, _ := newTestBook()
	repo.list = []project.Project{{ID: "p00000001", Name: "harbor", Folders: []string{app}}, {ID: "p00000002", Name: "northwind", Folders: []string{app + "/"}}}
	if _, err := b.Edit("northwind", func(*project.Project) error { return nil }); errCode(err) != 409 || !strings.Contains(err.Error(), "harbor") {
		t.Errorf("the second as it is: %v", err)
	}
	if _, err := b.Edit("harbor", func(*project.Project) error { return nil }); errCode(err) != 409 || !strings.Contains(err.Error(), "northwind") {
		t.Errorf("the first as it is: %v", err)
	}
}

// Remove takes the project off and nothing else; a name it doesn't know is
// a 404 and writes nothing.
func TestBookRemove(t *testing.T) {
	b, repo, _ := newTestBook()
	h, _ := b.Add(project.Project{Name: "harbor", Folders: []string{app}})
	b.Add(project.Project{Name: "quay", Folders: []string{quay}})
	writes := repo.writes
	if err := b.Remove("nope"); errCode(err) != 404 || err.Error() != "no project called nope" || repo.writes != writes {
		t.Errorf("no such project: %v", err)
	}
	if err := b.Remove(h.ID); err != nil {
		t.Fatal(err)
	}
	if got := repo.List(); len(got) != 1 || got[0].Name != "quay" {
		t.Errorf("after remove: %+v", got)
	}
}

// A start: the project first, then whether this service can start, then
// the tool, the prompt, the account and the folder, each refused in the
// API's words; then the agent, with the project's tool, account and name
// unless the start picks others. The first prompt is checked, not sent.
func TestBookStartIn(t *testing.T) {
	b, _, st := newTestBook()
	b.Add(project.Project{Name: "harbor", Folders: []string{app, web}, Tool: "claude", Account: "work"})
	b.Add(project.Project{Name: "notes", Folders: []string{"~/notes"}, Tool: "codex"})
	if _, err := b.StartIn("nope", Start{}); errCode(err) != 404 {
		t.Errorf("no such project, no starter: %v", err)
	}
	if _, err := b.StartIn("harbor", Start{}); errCode(err) != 503 || err.Error() != "this service can't start agents (demo mode)" {
		t.Errorf("no starter: %v", err)
	}
	if b.CanStart() {
		t.Error("CanStart without a starter")
	}
	b.starter = func() Starter { return st }
	if !b.CanStart() {
		t.Error("CanStart with a starter")
	}
	for _, c := range []struct {
		o   Start
		msg string
	}{
		{Start{Tool: "vim"}, "tool must be one of claude, codex, shell"},
		{Start{Prompt: "fix\x1b[2J it"}, "the prompt has control characters: only text, newlines and tabs can be typed"},
		{Start{Prompt: strings.Repeat("x", 4001)}, "the prompt is longer than 4000 bytes"},
		{Start{Account: "nobody"}, "no Claude account called nobody"},
		{Start{Folder: quay}, quay + " isn't one of harbor's folders"},
	} {
		if _, err := b.StartIn("harbor", c.o); errCode(err) != 400 || err.Error() != c.msg {
			t.Errorf("%+v: %v, want %q", c.o, err, c.msg)
		}
	}
	// The checks run in that order.
	for _, c := range []struct {
		o   Start
		msg string
	}{
		{Start{Tool: "vim", Prompt: "\x01", Account: "nobody", Folder: quay}, "tool must be one of claude, codex, shell"},
		{Start{Prompt: "\x01", Account: "nobody", Folder: quay}, "the prompt has control characters: only text, newlines and tabs can be typed"},
		{Start{Account: "nobody", Folder: quay}, "no Claude account called nobody"},
	} {
		if _, err := b.StartIn("harbor", c.o); err == nil || err.Error() != c.msg {
			t.Errorf("%+v: %v, want %q", c.o, err, c.msg)
		}
	}
	if len(st.created) != 0 {
		t.Fatalf("a refused start started %+v", st.created)
	}
	s, err := b.StartIn("HARBOR", Start{Prompt: "  fix the tests \n\n", Folder: " " + web + "/ ", Title: "  "})
	if err != nil || s != (Started{ID: "a1", Project: "harbor", Folder: web, Tool: "claude", Prompt: "  fix the tests"}) {
		t.Fatalf("start: %+v %v", s, err)
	}
	if s, err := b.StartIn("harbor", Start{Tool: "codex", Title: " lab ", Prompt: " "}); err != nil || s.Tool != "codex" || s.Prompt != "" || s.Folder != app {
		t.Errorf("codex: %+v %v", s, err)
	}
	if s, err := b.StartIn("notes", Start{Folder: "~/notes/"}); err != nil || s.Tool != "codex" || s.Folder != "/home/sam/notes" {
		t.Errorf("~/: %+v %v", s, err)
	}
	if s, err := b.StartIn("notes", Start{Tool: "claude", Account: "work"}); err != nil || s.Tool != "claude" {
		t.Errorf("claude in a codex project: %+v %v", s, err)
	}
	want := []controller.CreateOpts{
		{Dir: web, Title: "harbor", Tool: "claude", Account: "work"},
		{Dir: app, Title: "lab", Tool: "codex"},
		{Dir: "/home/sam/notes", Title: "notes", Tool: "codex"},
		{Dir: "/home/sam/notes", Title: "notes", Tool: "claude", Account: "work"},
	}
	if !reflect.DeepEqual(st.created, want) {
		t.Errorf("created:\n%+v\nwant:\n%+v", st.created, want)
	}
	if len(st.prompted) != 0 || len(st.waited) != 0 {
		t.Error("StartIn sent the prompt itself")
	}
	st.fail = errors.New("tmux is not installed")
	if _, err := b.StartIn("harbor", Start{}); errCode(err) != 400 || err.Error() != "tmux is not installed" {
		t.Errorf("a start that failed: %v", err)
	}
	// The first prompt: sent once the agent is ready (a minute at most).
	sends := 0
	b.FirstPrompt(s, func(prompt.SendMode) (string, error) { sends++; return "", nil }, agentsvc.FirstQueue{})
	if !reflect.DeepEqual(st.waited, []string{"a1 1m0s"}) || sends != 1 {
		t.Errorf("first prompt: %v, sent %d times", st.waited, sends)
	}
}

// MCP's view of the list: no hat, folders added and removed one at a time
// through the same checks as an edit, a hat set on the page kept, and a
// start with no first prompt.
func TestBookForMCP(t *testing.T) {
	b, _, st := newTestBook()
	p, err := b.CreateProject(controller.ProjectInfo{Name: "harbor", Folders: []string{app, "~/notes"}, Tool: "claude", Account: "work"})
	if err != nil || !reflect.DeepEqual(p.Folders, []string{app, "/home/sam/notes"}) || p.ID == "" || p.Account != "work" {
		t.Fatalf("create: %+v %v", p, err)
	}
	if _, err := b.CreateProject(controller.ProjectInfo{Name: "harbor", Folders: []string{quay}}); errCode(err) != 409 {
		t.Errorf("same name: %v", err)
	}
	b.Edit("harbor", func(p *project.Project) error { p.Hat = &project.Hat{Shape: "cap", Color: "blue"}; return nil })
	name := "dock"
	p, err = b.ChangeProject(p.ID, controller.ProjectChange{Name: &name, AddFolders: []string{web}, RemoveFolders: []string{"/home/sam/notes/"}})
	if err != nil || p.Name != "dock" || !reflect.DeepEqual(p.Folders, []string{app, web}) {
		t.Fatalf("change: %+v %v", p, err)
	}
	if got := b.List()[0]; got.Hat == nil || got.Hat.Shape != "cap" {
		t.Errorf("the hat went: %+v", got)
	}
	for _, c := range []struct {
		c   controller.ProjectChange
		msg string
	}{
		{controller.ProjectChange{RemoveFolders: []string{quay}}, quay + " isn't one of dock's folders"},
		{controller.ProjectChange{RemoveFolders: []string{app, web}}, "a project keeps at least one folder: remove the project instead"},
	} {
		if _, err := b.ChangeProject("dock", c.c); errCode(err) != 400 || err.Error() != c.msg {
			t.Errorf("%+v: %v", c.c, err)
		}
	}
	empty := ""
	if p, err := b.ChangeProject("dock", controller.ProjectChange{Tool: &empty, Account: &empty}); err != nil || p.Tool != "" || p.Account != "" {
		t.Errorf("tool and account back to the defaults: %+v %v", p, err)
	}
	if l := b.ListProjects(); len(l) != 1 || l[0].Name != "dock" || l[0].ID != p.ID || !reflect.DeepEqual(l[0].Folders, []string{app, web}) {
		t.Errorf("list: %+v", l)
	}
	if _, err := b.StartInProject("dock", controller.ProjectStartOpts{}); errCode(err) != 503 {
		t.Errorf("start without a starter: %v", err)
	}
	b.starter = func() Starter { return st }
	s, err := b.StartInProject("dock", controller.ProjectStartOpts{Folder: web, Tool: "shell", Title: "lab"})
	if err != nil || s != (controller.ProjectStartedAgent{ID: "a1", Project: "dock", Folder: web, Tool: "shell"}) ||
		st.created[0] != (controller.CreateOpts{Dir: web, Title: "lab", Tool: "shell"}) {
		t.Errorf("start: %+v %v %+v", s, err, st.created)
	}
	if err := b.RemoveProject("dock"); err != nil || len(b.ListProjects()) != 0 {
		t.Errorf("remove: %v", err)
	}
	if err := b.RemoveProject("dock"); errCode(err) != 404 {
		t.Errorf("removed twice: %v", err)
	}
}
