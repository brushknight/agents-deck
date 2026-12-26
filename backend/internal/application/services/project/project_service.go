// Package project is the service behind the project commands: create,
// change and remove a project, and start an agent in one. The bus has
// already checked the caller when a method runs. Book (project_book.go)
// keeps the list and applies the rules (domain/project) to every change,
// from MCP and from the Settings page alike. For MCP's commands
// (this file) the service passes the command on to the book
// (controller.ProjectBook) and words the audit line; the page's are in
// project_page.go.
package project

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectcreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectupdate"
)

// Service runs the project commands.
type Service struct {
	book func() controller.ProjectBook
}

// NewService is the service over the project list book gives when a
// command runs (nil: this service has no projects).
func NewService(book func() controller.ProjectBook) *Service { return &Service{book: book} }

// Register puts every project command on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Create)
	bus.Register(b, s.Update)
	bus.Register(b, s.Remove)
}

// Changed is the project a command left, and its audit line.
type Changed struct {
	Project controller.ProjectInfo // the project as it is now; empty after a remove
	lines   []bus.Line
}

// Lines: one line once the change reached the project list, none when it
// stopped before (a wrong argument, no project list).
func (c Changed) Lines() []bus.Line { return c.lines }

// changed is the answer for a change the list made or refused: what was
// changed (detail) and how it went.
func changed(p controller.ProjectInfo, action, detail string, err error) (Changed, error) {
	l := bus.Line{Action: action, Status: 200, Detail: detail}
	if err != nil {
		l.Status = 400
		p = controller.ProjectInfo{}
	}
	return Changed{Project: p, lines: []bus.Line{l}}, err
}

var errNoProjects = apperrors.With(apperrors.ErrUnavailable, "projects are not available on this service")

func required(what string) error { return apperrors.With(apperrors.ErrInvalid, what+" is required") }

// Create adds a project.
func (s *Service) Create(_ context.Context, c projectcreate.ProjectCreateCommand) (Changed, error) {
	book := s.book()
	if book == nil {
		return Changed{}, errNoProjects
	}
	if c.Project == "" {
		return Changed{}, required("name")
	}
	p, err := book.CreateProject(controller.ProjectInfo{Name: c.Project, Folders: c.Folders, Tool: c.Tool, Account: c.Account})
	return changed(p, "create project", c.Project, err)
}

// Update renames a project, changes its folders, or its tool or account.
func (s *Service) Update(_ context.Context, c projectupdate.ProjectUpdateCommand) (Changed, error) {
	book := s.book()
	if book == nil {
		return Changed{}, errNoProjects
	}
	if c.Project == "" {
		return Changed{}, required("project")
	}
	if c.NewName != nil && *c.NewName == "" {
		return Changed{}, apperrors.With(apperrors.ErrInvalid, "name can't be empty: leave it out to keep the name")
	}
	p, err := book.ChangeProject(c.Project, controller.ProjectChange{Name: c.NewName, Tool: c.Tool, Account: c.Account,
		AddFolders: c.AddFolders, RemoveFolders: c.RemoveFolders})
	return changed(p, "change project", c.Project, err)
}

// Remove takes a project off the list.
func (s *Service) Remove(_ context.Context, c projectremove.ProjectRemoveCommand) (Changed, error) {
	book := s.book()
	if book == nil {
		return Changed{}, errNoProjects
	}
	if c.Project == "" {
		return Changed{}, required("project")
	}
	return changed(controller.ProjectInfo{}, "remove project", c.Project, book.RemoveProject(c.Project))
}
