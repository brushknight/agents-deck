package main

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/accounts"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pets"
	"github.com/brushknight/agents-deck/backend/internal/paths"
)

// The books are the deck's hats and pets sources.
var (
	_ deck.Hats = (*hats.Book)(nil)
	_ deck.Pets = (*pets.Book)(nil)
)

// hatsAndPets gives the deck's state each agent's hat, account and pet.
// needs: demoMode, st, deckModel, fleet
// sets: book, petBook; deckModel.Hats, deckModel.Accounts, deckModel.Pets
func (w *wiring) hatsAndPets() {
	demoMode, st, dm, fleet := w.demoMode, w.st, w.deckModel, w.fleet

	book := &hats.Book{Path: paths.Config()}
	dm.Hats = book
	if fleet != nil {
		dm.Hats = deck.HatFunc(demoHats(fleet, book))
	}
	dm.Accounts = deck.AccountFunc(accounts.Of)
	// Agent pets (off by default): they eat the agents' tokens.
	petsPath := paths.Pets()
	if *demoMode {
		petsPath = ""
	}
	petBook := pets.Open(petsPath, petSettings(configfile.At(paths.Config()), pets.Settings(paths.Config())))
	dm.Pets = petBook
	w.run("pets", func(ctx context.Context) {
		petBook.Follow(st.Subscribe, func() []pets.Sight {
			var out []pets.Sight
			for _, e := range st.Entries() {
				out = append(out, pets.Sight{ID: e.A.ID, Session: e.SessionID, Tokens: e.A.Tokens, Status: e.A.Status})
			}
			return out
		}, st.Touch, ctx.Done())
	})

	w.book, w.petBook = book, petBook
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
