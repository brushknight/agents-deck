package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectcreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectupdate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/projectlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// The projects are the project service's (services/project), with their
// rules in domain/project. Every handler here asks its query or sends its
// command marked Local, as the caller the listener checked. What stays here
// is where the list is kept (projects.json, projectFile) and the index of
// which project each agent is in (projectmatch.go), which every read and
// write of the list refreshes.

// projectStore guards projects.json in the data folder.
type projectStore struct {
	mu   sync.Mutex
	once sync.Once
	book *projectsvc.Book
}

func (a *Admin) projectsPath() string { return filepath.Join(a.DataDir, "projects.json") }

// projectBook is the project list with its rules, kept in ProjectStore
// (the shared feed) or else in projects.json: the page's commands and
// MCP's project tools both change it through here.
func (a *Admin) projectBook() *projectsvc.Book {
	a.projects.once.Do(func() {
		var repo repository.ProjectRepository = projectFile{a}
		switch {
		case a.ProjectStore != nil:
			repo = indexedProjects{a, a.ProjectStore}
		case a.FeedProblem != "":
			repo = frozenProjects{projectFile{a}, a.FeedProblem}
		}
		a.projects.book = projectsvc.NewBook(repo, projectMachine{}, func() projectsvc.Starter { return a.Starter })
	})
	return a.projects.book
}

// ProjectsChanged reads the project list again after it changed where it
// is kept (on another machine, through the shared feed): the index agents
// are matched against is rebuilt, and the screens redraw when an agent's
// project changed.
func (a *Admin) ProjectsChanged() { a.Projects() }

// indexedProjects is the project list kept elsewhere (ProjectStore): each
// read and write refreshes the index, as projectFile does.
type indexedProjects struct {
	a     *Admin
	inner repository.ProjectRepository
}

func (r indexedProjects) List() []project.Project {
	list := r.inner.List()
	r.a.reindex(list)
	return list
}

func (r indexedProjects) Edit(fn func(list []project.Project) ([]project.Project, error)) error {
	var kept []project.Project
	err := r.inner.Edit(func(list []project.Project) ([]project.Project, error) {
		out, err := fn(list)
		kept = out
		return out, err
	})
	if err != nil {
		return err
	}
	r.a.reindex(kept)
	return nil
}

// frozenProjects is projects.json read, never written: the list is on the
// shared feed, which can't be opened now (FeedProblem).
type frozenProjects struct {
	projectFile
	why string
}

// List reads projects.json without changing anything on disk: no ids
// written, nothing set aside. A project kept without an id gets one from
// its name for the time being.
func (f frozenProjects) List() []project.Project {
	f.a.projects.mu.Lock()
	defer f.a.projects.mu.Unlock()
	var file struct {
		Projects []project.Project `json:"projects"`
	}
	list := []project.Project{}
	if raw, err := os.ReadFile(f.a.projectsPath()); err == nil && json.Unmarshal(raw, &file) == nil && file.Projects != nil {
		list = file.Projects
	}
	for i := range list {
		p := &list[i]
		if len(p.Folders) == 0 && p.Folder != "" {
			p.Folders = []string{p.Folder}
		}
		if p.ID == "" {
			sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(p.Name))))
			p.ID = "p" + hex.EncodeToString(sum[:4])
		}
	}
	f.a.reindex(list)
	return list
}

func (f frozenProjects) Edit(func(list []project.Project) ([]project.Project, error)) error {
	return project.Refuse(project.CodeUnavailable, "projects can't be changed now: "+f.why)
}

// Projects is the stored list, in the order it was made, with each
// project's folders in full.
func (a *Admin) Projects() []project.Project { return a.projectBook().List() }

// MCPProjects is the project list for MCP's project tools: every change
// goes through the same rules as the page's.
func (a *Admin) MCPProjects() *projectsvc.Book { return a.projectBook() }

// projectFile is projects.json, the project list's one reader and writer
// (repository.ProjectRepository). Each read and write refreshes the index.
type projectFile struct{ a *Admin }

var _ repository.ProjectRepository = projectFile{}

func (f projectFile) List() []project.Project {
	f.a.projects.mu.Lock()
	defer f.a.projects.mu.Unlock()
	return f.a.readProjects()
}

func (f projectFile) Edit(fn func(list []project.Project) ([]project.Project, error)) error {
	f.a.projects.mu.Lock()
	defer f.a.projects.mu.Unlock()
	list, err := fn(f.a.readProjects())
	if err != nil {
		return err
	}
	return f.a.writeProjects(list)
}

// readProjects reads projects.json and builds the index agents are matched
// against from it (projectmatch.go).
func (a *Admin) readProjects() []project.Project {
	list := a.loadProjects()
	a.reindex(list)
	return list
}

func (a *Admin) loadProjects() []project.Project {
	var file struct {
		Projects []project.Project `json:"projects"`
	}
	if filestore.ReadJSON(a.projectsPath(), &file) != nil {
		return []project.Project{} // none yet, or set aside (filestore logs it)
	}
	if file.Projects == nil {
		return []project.Project{}
	}
	// Projects kept by an older version have one folder and no id: given
	// them here, and kept so the id stays the same.
	changed := false
	for i := range file.Projects {
		p := &file.Projects[i]
		if len(p.Folders) == 0 && p.Folder != "" {
			p.Folders, changed = []string{p.Folder}, true
		}
		if p.ID == "" {
			p.ID, changed = projectsvc.NewID(), true
		}
	}
	if changed {
		if err := a.writeProjects(file.Projects); err != nil {
			log.Printf("projects.json: %v", err)
		}
	}
	return file.Projects
}

func (a *Admin) writeProjects(list []project.Project) error {
	for i := range list {
		list[i].Path, list[i].Paths, list[i].Elsewhere, list[i].Aliases = "", nil, nil, nil
	}
	if err := os.MkdirAll(a.DataDir, 0o700); err != nil {
		return err
	}
	if err := filestore.WriteJSON(a.projectsPath(), map[string]any{"projects": list}); err != nil {
		return err
	}
	a.reindex(list)
	return nil
}

// projectMachine is what the project rules ask of this computer
// (project.Machine): home folders, folders and Claude accounts.
type projectMachine struct{}

func (projectMachine) Expand(path string) string { return expandHome(path) }

func (projectMachine) IsDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func (projectMachine) HasAccount(name string) bool {
	_, ok := accounts.Find(name)
	return ok
}

// expandHome turns a leading ~/ into the home folder.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// ---- the routes ---------------------------------------------------------------------

// projectsList is GET /admin/v1/projects.
func (a *Admin) projectsList(w http.ResponseWriter, r *http.Request) {
	l, err := bus.Ask[projectlist.ProjectListQuery, projectsvc.Listed](r.Context(), a.queries(),
		projectlist.ProjectListQuery{Caller: a.caller(r)})
	if err != nil {
		writeQueryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// projectsAdd is POST /admin/v1/projects {"name", "folders", "tool", "account", "hat"}.
func (a *Admin) projectsAdd(w http.ResponseWriter, r *http.Request) {
	m := projectcreate.ProjectCreatePageCommand{Body: r.Body, Caller: a.caller(r)}
	if p, ok := send[projectcreate.ProjectCreatePageCommand, project.Project](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, p)
	}
}

// projectAction is POST /admin/v1/projects/{name}/{action}: update (the
// whole project, its name too), remove, or start {"prompt", "tool",
// "account", "folder", "title"}. {name} is the project's name or its id.
func (a *Admin) projectAction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	switch r.PathValue("action") {
	case "update":
		m := projectupdate.ProjectUpdatePageCommand{Project: name, Body: r.Body, Caller: a.caller(r)}
		if p, ok := send[projectupdate.ProjectUpdatePageCommand, project.Project](a, w, r, m); ok {
			writeJSON(w, http.StatusOK, p)
		}
	case "remove":
		m := projectremove.ProjectRemovePageCommand{Project: name, Caller: a.caller(r)}
		if _, ok := send[projectremove.ProjectRemovePageCommand, struct{}](a, w, r, m); ok {
			w.WriteHeader(http.StatusNoContent)
		}
	case "start":
		m := agentstart.ProjectStartPageCommand{Project: name, Body: r.Body, Caller: a.caller(r)}
		if s, ok := send[agentstart.ProjectStartPageCommand, projectsvc.Started](a, w, r, m); ok {
			writeJSON(w, http.StatusAccepted, map[string]any{"id": s.ID, "project": s.Project,
				"folder": s.Folder, "tool": s.Tool, "prompted": s.Prompt != ""})
		}
	default:
		writeErr(w, http.StatusNotFound, "unknown action: update, remove or start")
	}
}
