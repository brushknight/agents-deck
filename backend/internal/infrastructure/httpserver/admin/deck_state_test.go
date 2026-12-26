package admin

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The agent counts, a project's day and the diagnostics read the deck's
// state from the model serve hands the admin API, with all its sources:
// here, another machine's agent and an account.
func TestStateReadsTheDeckModel(t *testing.T) {
	st := store.New(nil, "made-up", "0")
	st.Add(&sessions.Entry{A: model.Agent{ID: "a1", Tool: "claude"}, Account: "work"})
	m := deck.New(st)
	m.Accounts = deck.AccountFunc(func(name, _ string) *model.Account { return &model.Account{Name: name} })
	m.Remote = deck.RemoteFunc(func() []model.Agent { return []model.Agent{{ID: "far1@attic"}} })
	a := &Admin{Store: st, Deck: m}
	got := a.state().Agents
	if len(got) != 2 || got[1].ID != "far1@attic" || got[0].Account == nil || got[0].Account.Name != "work" {
		t.Errorf("state: %+v", got)
	}
}
