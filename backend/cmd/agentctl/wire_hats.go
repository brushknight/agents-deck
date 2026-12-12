package main

import (
	"github.com/brushknight/agents-deck/backend/internal/accounts"
	"github.com/brushknight/agents-deck/backend/internal/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/pets"
)

// hatsAndPets gives the store each agent's hat, account and pet.
// needs: demoMode, st, fleet
// sets: book, petBook; st.Hat, st.Account, st.Pet
func (w *wiring) hatsAndPets() {
	demoMode, st, fleet := w.demoMode, w.st, w.fleet

	book := &hats.Book{Path: paths.Config()}
	st.Hat = book.For
	if fleet != nil {
		st.Hat = demoHats(fleet, book)
	}
	st.Account = accounts.Of
	// Agent pets (off by default): they eat the agents' tokens.
	petsPath := paths.Pets()
	if *demoMode {
		petsPath = ""
	}
	settings := pets.Settings(paths.Config())
	petBook := pets.Open(petsPath, func() pets.Config {
		if configfile.At(paths.Config()).Broken() != nil {
			return pets.Defaults() // never half read from a broken config.json
		}
		return settings()
	})
	st.Pet = petBook.View
	go petBook.Follow(st.Subscribe, func() []pets.Sight {
		var out []pets.Sight
		for _, e := range st.Entries() {
			out = append(out, pets.Sight{ID: e.A.ID, Session: e.SessionID, Tokens: e.A.Tokens, Status: e.A.Status})
		}
		return out
	}, st.Touch, nil)

	w.book, w.petBook = book, petBook
}
