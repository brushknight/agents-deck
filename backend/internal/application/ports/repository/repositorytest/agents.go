// Package repositorytest is the contract every adapter of the repository
// ports meets. Each adapter's package runs it: filestore against a file in a
// folder of the test's own, memory as it is.
package repositorytest

import (
	"reflect"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Records are two agents with every kept field set, and a third with none.
func Records() []agent.Record {
	at := func(m int) time.Time { return time.Date(2026, 1, 12, 9, m, 0, 0, time.UTC) }
	rank := 70
	return []agent.Record{
		{Agent: model.Agent{ID: "k3f9a2", Slot: 0, Title: "checkout-api", Tool: "claude", Status: model.Waiting, StatusSince: at(5),
			Cwd: "/work/shop/checkout", Folder: "checkout", LastPrompt: "fix the failing test", StartedAt: at(0), UpdatedAt: at(5),
			Waiting:   &model.Prompt{ID: "p3", Kind: "question", Options: []model.Option{{Key: "1", Label: "red"}, {Key: "2", Label: "blue"}}},
			Subagents: []model.Subagent{{ID: "sa1", Title: "find the tests"}}, Tokens: model.Tokens{Input: 1200, Output: 300},
			Hat: &model.Hat{Shape: "beanie", Color: "teal", Auto: true}, Account: &model.Account{Name: "work", Color: "blue"},
			Project: &model.Project{ID: "p2docs", Name: "Docs"},
			Pet:     &model.Pet{Name: "Pixel", Stage: "kid", Level: 5, Ate: 90000, Hat: &model.PetHat{Shape: "crown", Color: "pink"}}},
			SessionID: "0b7c1a52-1111-4222-8333-944455556666", Transcript: "/work/.claude/projects/-work-shop/0b7c1a52.jsonl",
			TmuxName: "a-k3f9a2", TitleSet: true, Account: "work", AttnHome: 3, PromptN: 3, WorkDay: "2026-01-12", Worked: 95 * time.Minute,
			Rank: &rank, ProjectSet: true, ProjectID: "p2docs",
			Form: &agent.Form{PromptID: "p3", Step: 1, Picked: [][]int{{0}, nil}, Answered: []bool{true, false},
				Questions: []agent.FormQuestion{{Question: "Which color?", Options: []agent.FormOption{{Label: "red"}, {Label: "blue"}}},
					{Question: "Toppings?", Multi: true, Options: []agent.FormOption{{Label: "cheese"}}}}}},
		{Agent: model.Agent{ID: "r5t1nb", Slot: 3, Title: "sim", Tool: "claude", Status: model.Error, StatusSince: at(8),
			Error: &model.ErrInfo{Message: "the model is overloaded"}, Activity: &model.Activity{Tool: "Edit", Detail: "a.go"}},
			Sim: true},
		{Agent: model.Agent{ID: "h0m3l4", Slot: 4, Tool: "shell", Status: model.Exited}},
	}
}

// RunAgents checks one AgentRepository against the contract. fresh gives a
// repository with nothing kept yet; two calls give two that don't share.
func RunAgents(t *testing.T, fresh func(t *testing.T) repository.AgentRepository) {
	t.Helper()
	load := func(r repository.AgentRepository) []agent.Record {
		t.Helper()
		got, err := r.Load()
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		return got
	}

	t.Run("first run", func(t *testing.T) {
		if got := load(fresh(t)); len(got) != 0 {
			t.Errorf("a new repository has %d records", len(got))
		}
	})

	t.Run("kept as saved", func(t *testing.T) {
		r := fresh(t)
		if err := r.Save(Records()); err != nil {
			t.Fatal(err)
		}
		if got := load(r); !reflect.DeepEqual(got, Records()) {
			t.Errorf("loaded\n%+v\nwant\n%+v", got, Records())
		}
	})

	t.Run("save replaces", func(t *testing.T) {
		r := fresh(t)
		if err := r.Save(Records()); err != nil {
			t.Fatal(err)
		}
		if err := r.Save(Records()[2:]); err != nil {
			t.Fatal(err)
		}
		if got := load(r); !reflect.DeepEqual(got, Records()[2:]) {
			t.Errorf("after saving one: %+v", got)
		}
		if err := r.Save(nil); err != nil {
			t.Fatal(err)
		}
		if got := load(r); len(got) != 0 {
			t.Errorf("after saving none: %d records", len(got))
		}
	})

	t.Run("worked out, not kept", func(t *testing.T) {
		r := fresh(t)
		recs := Records()
		recs[0].Agent.Stuck, recs[0].Agent.Rank = true, 99
		recs[0].Form.Typed = time.Now()
		if err := r.Save(recs); err != nil {
			t.Fatal(err)
		}
		got := load(r)
		if got[0].Agent.Stuck || got[0].Agent.Rank != 0 || !got[0].Form.Typed.IsZero() {
			t.Errorf("kept stuck %v, rank %d, typed %v", got[0].Agent.Stuck, got[0].Agent.Rank, got[0].Form.Typed)
		}
	})

	t.Run("shares nothing", func(t *testing.T) {
		r := fresh(t)
		recs := Records()
		if err := r.Save(recs); err != nil {
			t.Fatal(err)
		}
		changeAll(recs, "changed after save")
		changeAll(load(r), "changed after load")
		if again := load(r); !reflect.DeepEqual(again, Records()) {
			t.Errorf("a change outside reached what is kept:\n%+v", again)
		}
	})

	t.Run("each its own", func(t *testing.T) {
		a, b := fresh(t), fresh(t)
		if err := a.Save(Records()); err != nil {
			t.Fatal(err)
		}
		if got := load(b); len(got) != 0 {
			t.Errorf("another repository has %d records", len(got))
		}
	})
}

// changeAll changes everything recs point to (lists, the form, every
// pointer), so a repository that shares any of it with the caller shows it.
func changeAll(recs []agent.Record, to string) {
	for i := range recs {
		a := &recs[i].Agent
		if a.Waiting != nil {
			a.Waiting.Title = to
			for j := range a.Waiting.Options {
				a.Waiting.Options[j].Label = to
			}
		}
		if a.Activity != nil {
			a.Activity.Detail = to
		}
		if a.Error != nil {
			a.Error.Message = to
		}
		for j := range a.Subagents {
			a.Subagents[j].Title = to
		}
		if a.Hat != nil {
			a.Hat.Shape = to
		}
		if a.Account != nil {
			a.Account.Name = to
		}
		if a.Project != nil {
			a.Project.Name = to
		}
		if a.Pet != nil {
			a.Pet.Name = to
			if a.Pet.Hat != nil {
				a.Pet.Hat.Color = to
			}
		}
		if n := recs[i].Rank; n != nil {
			*n = 1
		}
		if f := recs[i].Form; f != nil {
			for q := range f.Questions {
				f.Questions[q].Question = to
				for o := range f.Questions[q].Options {
					f.Questions[q].Options[o].Label = to
				}
			}
			for q := range f.Picked {
				for o := range f.Picked[q] {
					f.Picked[q][o] = 9
				}
			}
			for q := range f.Answered {
				f.Answered[q] = !f.Answered[q]
			}
		}
	}
}
