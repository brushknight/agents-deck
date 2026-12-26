package daemon

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
)

// Only the word "no" stops an agent, on every path an answer takes: a
// permission prompt read off the pane (labels lowered), an AskUserQuestion
// option (labels as Claude sent them), and an agent in an app (Orca, herdr,
// cmux).
func TestOnlyNoStopsTheAgent(t *testing.T) {
	pane := claude.ParseOptions(" Do you want to make this edit?\n ❯ 1. Yes\n   2. Yes, allow all edits this session\n" +
		"   3. No, and tell Claude what to do differently (esc)")
	asked := []model.Option{{Key: "1", Label: "Now"}, {Key: "2", Label: "Node.js — the server runtime"},
		{Key: "3", Label: "No"}, {Key: "4", Label: "No thanks — leave it as it is"}, {Key: "5", Label: "None of these"}}
	for _, c := range []struct {
		name string
		opts []model.Option
		key  string
		want model.Status
	}{
		{"pane: yes", pane, "1", model.Running},
		{"pane: no, and tell Claude", pane, "3", model.Idle},
		{"pane: now", claude.ParseOptions("❯ 1. Now\n  2. Later"), "1", model.Running},
		{"asked: Now", asked, "1", model.Running},
		{"asked: Node.js", asked, "2", model.Running},
		{"asked: No", asked, "3", model.Idle},
		{"asked: No thanks", asked, "4", model.Idle},
		{"asked: None of these", asked, "5", model.Running},
	} {
		for _, app := range []bool{false, true} {
			t.Setenv("AGENTSTERM_HOME", t.TempDir())
			d := &Daemon{Store: store.New(nil, "test", "0"), term: &timedTerm{}}
			e := &sessions.Entry{Session: sessions.Tmux("a-x"), A: model.Agent{ID: store.NewID(), Tool: "claude", Status: model.Waiting,
				Waiting: &model.Prompt{ID: "p1", Kind: "question", Options: c.opts}}}
			var err error
			if app {
				term := &memory.Terminal{}
				term.Start("t1", "")
				e.External, e.A.External, e.A.App = true, true, "orca"
				d.Store.Add(e)
				err = d.answerInApp(term, terminal.Handle{App: "orca", ID: "t1"}, e.A.ID, "p1", c.key)
			} else {
				d.Store.Add(e)
				err = d.Answer(e.A.ID, "p1", c.key)
			}
			if got, _ := d.Store.Get(e.A.ID); err != nil || got.A.Status != c.want {
				t.Errorf("%s (in an app %v): %v, %s; want %s", c.name, app, err, got.A.Status, c.want)
			}
		}
	}
}
