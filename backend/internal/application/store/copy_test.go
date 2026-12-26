package store

import (
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// A copy someone reads without the lock keeps its own question, options,
// activity, error, subagents and question form while the daemon changes the
// agent's under the lock, and has no usage map. Run it with -race.
func TestCopiesOwnTheirQuestion(t *testing.T) {
	s := New(nil, "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Status: model.Waiting, Waiting: &model.Prompt{ID: "p1", Kind: "question",
		Options: []model.Option{{Key: "1", Label: "red"}, {Key: "2", Label: "blue"}}},
		Activity: &model.Activity{Tool: "Read"}, Error: &model.ErrInfo{Message: "none"},
		Subagents: []model.Subagent{{ID: "s1", Title: "look"}}},
		Form: &agent.Form{PromptID: "p1", Questions: []agent.FormQuestion{{Question: "colour?", Options: []agent.FormOption{{Label: "red"}}}},
			Picked: [][]int{{0}}, Answered: []bool{false}}})
	s.Update("a1", func(e *sessions.Entry) bool { e.SetUsage("m1", "opus", model.Tokens{Input: 1}); return true })
	e, _ := s.Get("a1")
	snap := snapshotOf(s)
	list := s.Entries()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 100 {
			s.Update("a1", func(e *sessions.Entry) bool {
				e.A.Waiting.Title = "changed"
				e.A.Waiting.Options[0].Label = "green"
				e.A.Waiting.Options = append(e.A.Waiting.Options[:1], model.Option{Key: "3", Label: "pink"})
				e.A.Activity.Tool, e.A.Error.Message, e.A.Subagents[0].Title = "Edit", "broke", "other"
				e.Form.Step, e.Form.Questions[0].Options[0].Label = 1, "green"
				e.Form.Picked[0][0], e.Form.Answered[0] = 1, true
				return true
			})
		}
	}()
	for range 100 {
		for _, c := range []sessions.Entry{e, list[0]} {
			f := c.Form
			if c.Usage != nil || f.Step != 0 || f.Questions[0].Options[0].Label != "red" || f.Picked[0][0] != 0 || f.Answered[0] {
				t.Fatalf("a copy's form changed: %+v", f)
			}
		}
		for _, a := range []model.Agent{e.A, snap.Agents[0], list[0].A} {
			if a.Activity.Tool != "Read" || a.Error.Message != "none" || a.Subagents[0].Title != "look" {
				t.Fatalf("a copy changed: %+v %+v %+v", a.Activity, a.Error, a.Subagents)
			}
		}
		for _, w := range []*model.Prompt{e.A.Waiting, snap.Agents[0].Waiting, list[0].A.Waiting} {
			if w.Title != "" || w.Options[0].Label != "red" || w.Options[1].Label != "blue" {
				t.Fatalf("a copy changed: %+v", w)
			}
		}
	}
	wg.Wait()
}
