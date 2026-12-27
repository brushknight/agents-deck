package project

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// Book is the project list with its rules (domain/project): every change,
// from the Settings page or from MCP, is checked here and kept through the
// one repository. It is MCP's controller.ProjectBook too.
type Book struct {
	repo    repository.ProjectRepository
	machine project.Machine
	starter func() Starter
}

// Starter starts agents in a project's folder and waits for them to get
// ready for their first prompt (the live daemon).
type Starter interface {
	controller.Starter
}

// NewBook is the project list kept in repo, checked against machine.
// starter gives what starts agents when a start runs (nil, or a nil
// result: this service can't start agents, as in the demo).
func NewBook(repo repository.ProjectRepository, machine project.Machine, starter func() Starter) *Book {
	return &Book{repo: repo, machine: machine, starter: starter}
}

var _ controller.ProjectBook = (*Book)(nil)

func (b *Book) startWith() Starter {
	if b.starter == nil {
		return nil
	}
	return b.starter()
}

// CanStart: this service can start agents.
func (b *Book) CanStart() bool { return b.startWith() != nil }

// List is the list, in the order it was made, with each project's folders
// in full.
func (b *Book) List() []project.Project { return project.WithPaths(b.repo.List(), b.machine) }

// NewID is "p" and 8 random hex digits.
func NewID() string {
	x := make([]byte, 4)
	_, _ = rand.Read(x)
	return "p" + hex.EncodeToString(x)
}

func invalid(err error) error { return project.Refuse(project.CodeInvalid, err.Error()) }

// Add checks p, gives it an id and adds it to the list.
func (b *Book) Add(p project.Project) (project.Project, error) {
	p.Elsewhere, p.Aliases = nil, nil // a new project has folders on this machine only
	p, err := project.Clean(p, b.machine)
	if err != nil {
		return p, invalid(err)
	}
	err = b.repo.Edit(func(list []project.Project) ([]project.Project, error) {
		if err := project.Fits(list, -1, p, b.machine); err != nil {
			return nil, err
		}
		if len(list) >= project.Max {
			return nil, project.Refuse(project.CodeInvalid, fmt.Sprintf("at most %d projects", project.Max))
		}
		p.ID = NewID()
		return append(list, p), nil
	})
	if err != nil {
		return p, err
	}
	return project.WithPaths([]project.Project{p}, b.machine)[0], nil
}

// Edit changes the project called name (or with that id): edit gets a copy
// to change, and the result is checked as a new project would be, its name
// and folders against the others. The id stays, and so do its folders on
// other machines (Elsewhere) and its aliases: only Folders, this
// machine's, change here.
func (b *Book) Edit(name string, edit func(p *project.Project) error) (project.Project, error) {
	var out project.Project
	err := b.repo.Edit(func(list []project.Project) ([]project.Project, error) {
		i := project.Find(list, name)
		if i < 0 {
			return nil, project.Missing(name)
		}
		p := list[i]
		p.Folders = append([]string(nil), p.Folders...)
		p.Tags = append([]string(nil), p.Tags...)
		if err := edit(&p); err != nil {
			out = p
			return nil, err
		}
		p.Elsewhere, p.Aliases = list[i].Elsewhere, list[i].Aliases
		p, err := project.Clean(p, b.machine)
		out = p
		if err != nil {
			return nil, invalid(err)
		}
		if err := project.Fits(list, i, p, b.machine); err != nil {
			return nil, err
		}
		p.ID = list[i].ID
		list[i], out = p, p
		return list, nil
	})
	if err != nil {
		return out, err
	}
	return project.WithPaths([]project.Project{out}, b.machine)[0], nil
}

// Remove takes the project off the list. Its folders and agents stay as
// they are.
func (b *Book) Remove(name string) error {
	return b.repo.Edit(func(list []project.Project) ([]project.Project, error) {
		i := project.Find(list, name)
		if i < 0 {
			return nil, project.Missing(name)
		}
		return append(list[:i], list[i+1:]...), nil
	})
}

// notHere says that a project has no folder on this machine, and where it
// has some.
func notHere(p project.Project) string {
	var on []string
	for _, f := range p.Elsewhere {
		if !slices.Contains(on, f.Machine) {
			on = append(on, f.Machine)
		}
	}
	if len(on) == 0 {
		return p.Name + " has no folder on this machine"
	}
	return p.Name + " has no folder on this machine: its folders are on " + strings.Join(on, ", ")
}

// Start is what to start in a project: each field is optional.
type Start struct {
	Prompt  string `json:"prompt"`  // its first task
	Tool    string `json:"tool"`    // instead of the project's
	Account string `json:"account"` // instead of the project's
	Folder  string `json:"folder"`  // one of its folders (default: the first)
	Title   string `json:"title"`   // its name on the deck (default: the project's)
}

// Started is an agent Start started. Prompt is the first task, checked,
// not sent yet: FirstPrompt sends it once the agent is ready, or queues it
// while the agent asks something first.
type Started struct {
	ID, Project, Folder, Tool, Prompt string
}

// StartIn starts an agent in one of the project's folders (the first,
// unless o picks another), with its tool and account unless o picks
// others.
func (b *Book) StartIn(name string, o Start) (Started, error) {
	list := b.List()
	i := project.Find(list, name)
	if i < 0 {
		return Started{}, project.Missing(name)
	}
	p := list[i]
	st := b.startWith()
	if st == nil {
		return Started{}, project.Refuse(project.CodeUnavailable, "this service can't start agents (demo mode)")
	}
	if len(p.Paths) == 0 {
		return Started{}, project.Refuse(project.CodeInvalid, notHere(p))
	}
	tool := p.Tool
	if o.Tool != "" {
		if !slices.Contains(project.Tools, o.Tool) {
			return Started{}, project.Refuse(project.CodeInvalid, "tool must be one of "+strings.Join(project.Tools, ", "))
		}
		tool = o.Tool
	}
	if tool == "" {
		tool = "claude"
	}
	first := ""
	if strings.TrimSpace(o.Prompt) != "" {
		t, err := prompt.NewText(o.Prompt)
		if err != nil {
			return Started{}, invalid(err)
		}
		first = string(t)
	}
	account := p.Account
	if o.Account != "" {
		if !b.machine.HasAccount(o.Account) {
			return Started{}, project.Refuse(project.CodeInvalid, "no Claude account called "+o.Account)
		}
		account = o.Account
	}
	if tool != "claude" {
		account = ""
	}
	dir := p.Path
	if o.Folder != "" {
		want, ok := filepath.Clean(b.machine.Expand(strings.TrimSpace(o.Folder))), false
		for _, f := range p.Paths {
			if filepath.Clean(f) == want {
				dir, ok = f, true
				break
			}
		}
		if !ok {
			return Started{}, project.Refuse(project.CodeInvalid, o.Folder+" isn't one of "+p.Name+"'s folders")
		}
	}
	title := strings.TrimSpace(o.Title)
	if title == "" {
		title = p.Name
	}
	id, err := st.Create(controller.CreateOpts{Dir: dir, Title: title, Tool: tool, Account: account})
	if err != nil {
		return Started{}, invalid(err)
	}
	return Started{ID: id, Project: p.Name, Folder: dir, Tool: tool, Prompt: first}, nil
}

// FirstPrompt sends a started agent its first task through send (see
// agentsvc.SendFirst: kept in its queue file at once, typed in once the
// agent is ready, or left in the queue while it asks something first), and logs what became of it: "first
// prompt queued" with why, or "first prompt not sent" with why.
func (b *Book) FirstPrompt(s Started, send agentsvc.FirstSend, q agentsvc.FirstQueue) {
	st := b.startWith()
	if st == nil {
		return
	}
	f, err := agentsvc.SendFirst(st, s.ID, send, q)
	switch {
	case err != nil:
		log.Printf("project %s: agent %s: first prompt not sent: %v", s.Project, s.ID, err)
	case !f.Prompted:
		log.Printf("project %s: agent %s: first prompt queued: %s", s.Project, s.ID, f.Note())
	}
}

// ---- MCP's view of the list (controller.ProjectBook) -------------------------------

func info(p project.Project) controller.ProjectInfo {
	i := controller.ProjectInfo{ID: p.ID, Name: p.Name, Folders: p.Paths, Tool: p.Tool, Account: p.Account, Tags: p.Tags}
	for _, f := range p.Elsewhere {
		i.Elsewhere = append(i.Elsewhere, controller.MachineFolder{Machine: f.Machine, Folder: f.Folder})
	}
	return i
}

// FindProject is the project a name (any case), id or alias names, as MCP
// shows it.
func (b *Book) FindProject(name string) (controller.ProjectInfo, bool) {
	list := b.List()
	i := project.Find(list, name)
	if i < 0 {
		return controller.ProjectInfo{}, false
	}
	return info(list[i]), true
}

// ListProjects is the list as MCP shows it.
func (b *Book) ListProjects() []controller.ProjectInfo {
	list := b.List()
	out := make([]controller.ProjectInfo, len(list))
	for i, p := range list {
		out[i] = info(p)
	}
	return out
}

// CreateProject adds a project (no hat: MCP doesn't set one).
func (b *Book) CreateProject(p controller.ProjectInfo) (controller.ProjectInfo, error) {
	added, err := b.Add(project.Project{Name: p.Name, Folders: p.Folders, Tool: p.Tool, Account: p.Account})
	if err != nil {
		return controller.ProjectInfo{}, err
	}
	return info(added), nil
}

// ChangeProject renames a project, adds and removes folders one at a time,
// or changes its tool or account; the rest, its hat too, stays.
func (b *Book) ChangeProject(name string, c controller.ProjectChange) (controller.ProjectInfo, error) {
	changed, err := b.Edit(name, func(p *project.Project) error {
		if c.Name != nil {
			p.Name = *c.Name
		}
		if c.Tool != nil {
			p.Tool = *c.Tool
		}
		if c.Account != nil {
			p.Account = *c.Account
		}
		for _, gone := range c.RemoveFolders {
			n := len(p.Folders)
			want := filepath.Clean(b.machine.Expand(gone))
			p.Folders = slices.DeleteFunc(p.Folders, func(f string) bool { return filepath.Clean(b.machine.Expand(f)) == want })
			if len(p.Folders) == n {
				return project.Refuse(project.CodeInvalid, gone+" isn't one of "+p.Name+"'s folders")
			}
		}
		p.Folders = append(p.Folders, c.AddFolders...)
		p.Folder = "" // Clean takes it from Folders (a lone Folder is an older client's one folder)
		if len(p.Folders) == 0 && len(p.Elsewhere) == 0 {
			return project.Refuse(project.CodeInvalid, "a project keeps at least one folder: remove the project instead")
		}
		return nil
	})
	if err != nil {
		return controller.ProjectInfo{}, err
	}
	return info(changed), nil
}

// RemoveProject takes a project off the list.
func (b *Book) RemoveProject(name string) error { return b.Remove(name) }

// StartInProject starts an agent in one of the project's folders; MCP's
// start_agent types the first prompt itself.
func (b *Book) StartInProject(name string, o controller.ProjectStartOpts) (controller.ProjectStartedAgent, error) {
	s, err := b.StartIn(name, Start{Folder: o.Folder, Tool: o.Tool, Account: o.Account, Title: o.Title})
	if err != nil {
		return controller.ProjectStartedAgent{}, err
	}
	return controller.ProjectStartedAgent{ID: s.ID, Project: s.Project, Folder: s.Folder, Tool: s.Tool}, nil
}
