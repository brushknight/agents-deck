package admin

import (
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

// Project is a piece of work you start agents in (domain/project).
type Project = project.Project

// ProjectHat is a project's hat: a shape and a colour from the deck's set.
type ProjectHat = project.Hat

// ProjectError is a project change refused, with the HTTP status it
// answers with.
type ProjectError = project.Error

// ProjectTools are the tools a project can start.
var ProjectTools = project.Tools

// MaxProjects caps the list.
const MaxProjects = project.Max

// Starter starts agents (the live daemon); nil in demo mode and in tests
// that don't start anything.
type Starter = projectsvc.Starter

// projectStore guards projects.json in the data folder.
type projectStore struct {
	mu   sync.Mutex
	once sync.Once
	book *projectsvc.Book
}

func (a *Admin) projectsPath() string { return filepath.Join(a.DataDir, "projects.json") }

// projectBook is the project list with its rules, kept in projects.json:
// the page's commands and MCP's project tools both change it through here.
func (a *Admin) projectBook() *projectsvc.Book {
	a.projects.once.Do(func() {
		a.projects.book = projectsvc.NewBook(projectFile{a}, projectMachine{}, func() projectsvc.Starter { return a.Starter })
	})
	return a.projects.book
}

// Projects is the stored list, in the order it was made, with each
// project's folders in full.
func (a *Admin) Projects() []Project { return a.projectBook().List() }

// MCPProjects is the project list for MCP's project tools: every change
// goes through the same rules as the page's.
func (a *Admin) MCPProjects() *projectsvc.Book { return a.projectBook() }

// projectFile is projects.json, the project list's one reader and writer
// (repository.ProjectRepository). Each read and write refreshes the index.
type projectFile struct{ a *Admin }

var _ repository.ProjectRepository = projectFile{}

func (f projectFile) List() []Project {
	f.a.projects.mu.Lock()
	defer f.a.projects.mu.Unlock()
	return f.a.readProjects()
}

func (f projectFile) Edit(fn func(list []Project) ([]Project, error)) error {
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
func (a *Admin) readProjects() []Project {
	list := a.loadProjects()
	a.reindex(list)
	return list
}

func (a *Admin) loadProjects() []Project {
	var file struct {
		Projects []Project `json:"projects"`
	}
	if filestore.ReadJSON(a.projectsPath(), &file) != nil {
		return []Project{} // none yet, or set aside (filestore logs it)
	}
	if file.Projects == nil {
		return []Project{}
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

func (a *Admin) writeProjects(list []Project) error {
	for i := range list {
		list[i].Path, list[i].Paths = "", nil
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
	if p, ok := send[projectcreate.ProjectCreatePageCommand, Project](a, w, r, m); ok {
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
		if p, ok := send[projectupdate.ProjectUpdatePageCommand, Project](a, w, r, m); ok {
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
