package project

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectcreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectupdate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/projectget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/projectlist"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// The Settings page's and Home's project calls (the management API): the
// list, one project, and add, save, remove and start. Each needs admin and
// is marked Local. A refusal is an apperrors.Refusal with the status the
// API has always answered.

// RegisterPage puts the page's project commands and queries on b, over
// the list book keeps. prompts gives the bus a started agent's first prompt
// goes in on (the agent commands'); nil, or nil from it: none is sent.
func RegisterPage(b *bus.Bus, book *Book, prompts func() *bus.Bus) {
	p := page{book, prompts}
	bus.Register(b, p.list)
	bus.Register(b, p.get)
	bus.Register(b, p.create)
	bus.Register(b, p.update)
	bus.Register(b, p.remove)
	bus.Register(b, p.start)
}

type page struct {
	book    *Book
	prompts func() *bus.Bus
}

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
	var in struct {
		project.Project
		Tags *[]string `json:"tags"` // missing (a page from before tags): the tags stay
	}
	if err := readJSON(c.Body, maxProjectBody, &in); err != nil {
		return in.Project, err
	}
	out, err := p.book.Edit(c.Project, func(p *project.Project) error {
		tags := p.Tags
		*p = in.Project
		p.Tags = tags
		if in.Tags != nil {
			p.Tags = *in.Tags
		}
		return nil
	})
	return out, refusal(err)
}

func (p page) remove(_ context.Context, c projectremove.ProjectRemovePageCommand) (struct{}, error) {
	return struct{}{}, refusal(p.book.Remove(c.Project))
}

// start starts the agent, then sends its first prompt after the answer, as
// every start does (agentsvc.SendFirst): typed in once the agent is ready,
// or kept in its queue while the agent asks something first (trusting its
// folder), typed in once that is answered. It goes in as the caller's
// prompt through the agent commands' bus: audited, under the agent's lock.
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
		commands := func() *bus.Bus {
			if p.prompts == nil {
				return nil
			}
			return p.prompts()
		}
		prompt1 := func(mode prompt.SendMode, keep bool) (string, error) {
			b := commands()
			if b == nil {
				return "", apperrors.ErrNoPrompts
			}
			sent, err := bus.Send[agentprompt.AgentPromptCommand, queuesvc.Sent](context.Background(), b,
				agentprompt.AgentPromptCommand{AgentID: s.ID, Text: s.Prompt, Mode: mode, Keep: keep, Caller: c.Caller})
			return sent.ID, err
		}
		send := func(mode prompt.SendMode) (string, error) { return prompt1(mode, false) }
		// Kept in the queue file while the agent gets ready: a deck restart
		// in that time doesn't lose it.
		q := agentsvc.FirstQueue{
			Keep: func() (string, error) { return prompt1(prompt.Queue, true) },
			TakeBack: func(qid string) (bool, error) {
				b := commands()
				if b == nil {
					return false, apperrors.ErrNoPrompts
				}
				_, err := bus.Send[queuecancel.QueueCancelCommand, struct{}](context.Background(), b,
					queuecancel.QueueCancelCommand{AgentID: s.ID, QueueID: qid, Caller: c.Caller})
				if errors.Is(err, apperrors.ErrNoQueued) {
					return false, nil
				}
				return err == nil, err
			},
		}
		go p.book.FirstPrompt(s, send, q)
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
