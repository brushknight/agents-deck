package agent

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// A new agent's title is kept apart from every title on the deck, other
// machines' agents too: the daemon reads them from the deck's model.
func TestUniqueTitleReadsTheDeckModel(t *testing.T) {
	st := store.New(nil, "made-up", "0")
	m := deck.New(st)
	m.Remote = deck.RemoteFunc(func() []model.Agent { return []model.Agent{{ID: "far1@attic", Title: "garden", Status: model.Idle}} })
	d := &Daemon{Store: st, Deck: m}
	if got := d.uniqueTitle("garden"); got != "garden-2" {
		t.Errorf("title %q, want garden-2", got)
	}
}
