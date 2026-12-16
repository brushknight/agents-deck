package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The status an answer or an interrupt leaves, and the error each refusal
// gives, sent through the bus as the API sends them.
func TestStatusAfterAnswerAndInterrupt(t *testing.T) {
	opts := []model.Option{{Key: "1", Label: "yes"}, {Key: "2", Label: "no, and tell Claude what to do"}}
	asking := func(id string, menu bool) *sessions.Entry {
		return &sessions.Entry{Session: sessions.Tmux("a-" + id), Menu: menu, A: model.Agent{ID: id, Tool: "claude", Status: model.Waiting,
			Waiting: &model.Prompt{ID: "p1", Kind: "question", Options: opts}}}
	}
	working := func(id string, s model.Status) *sessions.Entry {
		return &sessions.Entry{Session: sessions.Tmux("a-" + id), A: model.Agent{ID: id, Tool: "claude", Status: s}}
	}
	d := &Daemon{Store: store.New(nil, "test", "0"), term: &timedTerm{}}
	for _, e := range []*sessions.Entry{asking("menu", true), asking("yes", false), asking("no", false), asking("stale", false),
		asking("badkey", false), working("run", model.Running), working("wait", model.Waiting), working("gone", model.Exited)} {
		d.Store.Add(e)
	}
	b := bus.New(d.Locks(), nil, nil)
	agentsvc.Register(b, agentsvc.NewService(d))
	by := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	answer := func(id, promptID, key string) error {
		_, err := bus.Send[agentanswer.AgentAnswerCommand, agentsvc.Done](context.Background(), b,
			agentanswer.AgentAnswerCommand{AgentID: id, PromptID: promptID, Key: key, Caller: by})
		return err
	}
	interrupt := func(id string) error {
		_, err := bus.Send[agentinterrupt.AgentInterruptCommand, agentsvc.Done](context.Background(), b,
			agentinterrupt.AgentInterruptCommand{AgentID: id, Caller: by})
		return err
	}
	for _, c := range []struct {
		name string
		err  error
		id   string
		want model.Status
	}{
		{"a menu answer starts the agent", answer("menu", "p1", "1"), "menu", model.Starting},
		{"yes sends it back to work", answer("yes", "p1", "1"), "yes", model.Running},
		{"no stops it", answer("no", "p1", "2"), "no", model.Idle},
		{"interrupt stops a working agent", interrupt("run"), "run", model.Idle},
		{"interrupt stops an asking agent", interrupt("wait"), "wait", model.Idle},
		{"interrupt leaves an exited agent", interrupt("gone"), "gone", model.Exited},
	} {
		if c.err != nil {
			t.Errorf("%s: %v", c.name, c.err)
		}
		if e, _ := d.Store.Get(c.id); e.A.Status != c.want {
			t.Errorf("%s: %s, want %s", c.name, e.A.Status, c.want)
		}
	}
	if e, _ := d.Store.Get("menu"); e.Menu {
		t.Error("the menu is still open after its answer")
	}
	for _, c := range []struct {
		name      string
		err, want error
	}{
		{"an old question", answer("stale", "p0", "1"), apperrors.ErrStalePrompt},
		{"a key it doesn't offer", answer("badkey", "p1", "9"), apperrors.ErrBadKey},
		{"answer no agent", answer("nobody", "p1", "1"), apperrors.ErrAgentNotFound},
		{"interrupt no agent", interrupt("nobody"), apperrors.ErrAgentNotFound},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, c.err, c.want)
		}
	}
	for _, id := range []string{"stale", "badkey"} {
		if e, _ := d.Store.Get(id); e.A.Status != model.Waiting {
			t.Errorf("%s: a refused answer moved it to %s", id, e.A.Status)
		}
	}
}
