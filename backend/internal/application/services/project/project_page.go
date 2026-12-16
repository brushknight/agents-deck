package project

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectcreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectupdate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/projectget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/projectlist"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
)

// The Settings page's and Home's project calls (the management API): the
// list, one project, and add, save, remove and start. Each needs admin and
// is marked Local. A refusal is an apperrors.Refusal with the status the
// API has always answered.

// RegisterPage puts the page's project commands and queries on b, over
// the list book keeps.
func RegisterPage(b *bus.Bus, book *Book) {
	p := page{book}
	bus.Register(b, p.list)
	bus.Register(b, p.get)
	bus.Register(b, p.create)
	bus.Register(b, p.update)
	bus.Register(b, p.remove)
	bus.Register(b, p.start)
}

type page struct{ book *Book }

// Listed is the project list as the Settings page reads it.
type Listed struct {
	CanStart bool              `json:"canStart"`
	Projects []project.Project `json:"projects"`
	Tools    []string          `json:"tools"`
}

func (p page) list(_ context.Context, _ projectlist.ProjectListQuery) (Listed, error) {
	return Listed{Projects: p.book.List(), Tools: project.Tools, CanStart: p.book.CanStart()}, nil
}

func (p page) get(_ context.Context, q projectget.ProjectGetQuery) (project.Project, error) {
	list := p.book.List()
	i := project.Find(list, q.Project)
	if i < 0 {
		return project.Project{}, refusal(project.Missing(q.Project))
	}
	return list[i], nil
}

// The body limits the API has always kept: a project, and a start (its
// first prompt is up to 4000 bytes, escaped).
const (
	maxProjectBody = 4096
	maxStartBody   = 16 << 10
)

func (p page) create(_ context.Context, c projectcreate.ProjectCreatePageCommand) (project.Project, error) {
	var in project.Project
	if err := readJSON(c.Body, maxProjectBody, &in); err != nil {
		return in, err
	}
	out, err := p.book.Add(in)
	return out, refusal(err)
}

func (p page) update(_ context.Context, c projectupdate.ProjectUpdatePageCommand) (project.Project, error) {
	var in project.Project
	if err := readJSON(c.Body, maxProjectBody, &in); err != nil {
		return in, err
	}
	out, err := p.book.Edit(c.Project, func(p *project.Project) error { *p = in; return nil })
	return out, refusal(err)
}

func (p page) remove(_ context.Context, c projectremove.ProjectRemovePageCommand) (struct{}, error) {
	return struct{}{}, refusal(p.book.Remove(c.Project))
}

// start starts the agent, then types its first prompt once it is ready,
// after the answer.
func (p page) start(_ context.Context, c agentstart.ProjectStartPageCommand) (Started, error) {
	var o Start
	if err := readJSON(c.Body, maxStartBody, &o); err != nil {
		return Started{}, err
	}
	s, err := p.book.StartIn(c.Project, o)
	if err != nil {
		return s, refusal(err)
	}
	if s.Prompt != "" {
		go p.book.FirstPrompt(s)
	}
	return s, nil
}

// refusal is a project rule's refusal in the API's words, with its status;
// any other error (projects.json couldn't be written) as it is.
func refusal(err error) error {
	var e *project.Error
	if errors.As(err, &e) {
		return apperrors.Refuse(e.Code, e.Msg)
	}
	return err
}

// readJSON decodes an optional JSON body of at most max bytes (empty is
// fine); what can't be read is a 400.
func readJSON(body io.Reader, max int64, v any) error {
	if body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(body, max))
	if err != nil {
		return apperrors.Refuse(project.CodeInvalid, err.Error())
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return apperrors.Refuse(project.CodeInvalid, "the body is not valid JSON")
	}
	return nil
}
