package app

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	petsrule "github.com/brushknight/agents-deck/backend/internal/domain/pets"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/demo"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pets"
)

// The books are the deck's hats and pets sources.
var (
	_ deck.Hats = (*hats.Book)(nil)
	_ deck.Pets = (*pets.Book)(nil)
)

// HatsDeps is what the hats module needs.
type HatsDeps struct {
	Demo  bool
	Store *store.Store
	Deck  *deck.Model
	Fleet *demo.Demo // nil on a real deck
}

// HatsModule is the hats and pets books. It gives the deck's state each
// agent's hat, account and pet (Deck.Hats, Deck.Accounts, Deck.Pets).
type HatsModule struct {
	Book *hats.Book
	Pets *pets.Book
}

// NewHatsModule opens the books and gives the deck's state each agent's
// hat, account and pet.
func NewHatsModule(r *runner, d HatsDeps) *HatsModule {
	st, dm := d.Store, d.Deck
	book := &hats.Book{Path: paths.Config()}
	dm.Hats = book
	if d.Fleet != nil {
		dm.Hats = deck.HatFunc(demoHats(d.Fleet, book))
	}
	dm.Accounts = deck.AccountFunc(accounts.Of)
	// Agent pets (off by default): they eat the agents' tokens.
	petsPath := paths.Pets()
	if d.Demo {
		petsPath = ""
	}
	petBook := pets.Open(petsPath, petSettings(configfile.At(paths.Config()), pets.Settings(paths.Config())))
	dm.Pets = petBook
	r.run("pets", func(ctx context.Context) {
		petBook.Follow(st.Subscribe, func() []petsrule.Sight {
			var out []petsrule.Sight
			for _, e := range st.Entries() {
				out = append(out, petsrule.Sight{ID: e.A.ID, Session: e.SessionID, Tokens: e.A.Tokens, Status: e.A.Status})
			}
			return out
		}, st.Touch, ctx.Done())
	})
	return &HatsModule{Book: book, Pets: petBook}
}

func (a *App) wireHats() {
	a.hats = NewHatsModule(&a.runner, HatsDeps{Demo: a.cfg.Demo, Store: a.agents.Store, Deck: a.agents.Deck, Fleet: a.agents.Fleet})
}

// petSettings is the pets' settings from config.json, read by settings, or
// their defaults while the file is broken: never half read.
func petSettings(file repository.ConfigRepository, settings func() pets.Config) func() pets.Config {
	return func() pets.Config {
		if file.Broken() != nil {
			return pets.Defaults()
		}
		return settings()
	}
}
