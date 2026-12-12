package main

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/accounts"
	"github.com/brushknight/agents-deck/backend/internal/hats"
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
	petBook := pets.Open(petsPath, pets.Settings(paths.Config()))
	st.Pet = petBook.View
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
