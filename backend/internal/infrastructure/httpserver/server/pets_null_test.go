package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	petsrule "github.com/brushknight/agents-deck/backend/internal/domain/pets"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pets"
)

// A pets.json entry that is null is no pet: the deck's state shows the same
// as if the entry weren't there (a fresh egg), other pets keep theirs, and
// the next save leaves the null out. Before, reading the state panicked.
func TestNullPetReadsAsNoEntry(t *testing.T) {
	const older = `"b2":{"name":"Nib","hatchedAt":"2026-09-01T10:00:00Z","ate":200000,"seen":200000,"session":"s1","hearts":4}`
	pet := func(t *testing.T, file string) (*model.Pet, *model.Pet, string) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "pets.json")
		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		s, _ := newTestServer()
		s.Store.Add(&sessions.Entry{A: model.Agent{ID: "b2", Title: "two", Status: model.Idle, Slot: 1}})
		book := pets.Open(path, nil)
		s.DeckModel().Pets = book
		var a1, b2 *model.Pet
		for _, a := range s.DeckModel().Snapshot().Agents {
			switch a.ID {
			case "a1":
				a1 = a.Pet
			case "b2":
				b2 = a.Pet
			}
		}
		book.Feed([]petsrule.Sight{{ID: "b2", Session: "s1", Tokens: model.Tokens{Input: 200_000}}})
		if err := book.Save(); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(path)
		return a1, b2, string(raw)
	}
	same := func(x, y *model.Pet) bool {
		a, _ := json.Marshal(x)
		b, _ := json.Marshal(y)
		return string(a) == string(b)
	}
	for _, c := range []struct{ name, file, without string }{
		{"only a null", `{"a1": null}`, `{}`},
		{"a null among pets", `{"a1": null, ` + older + `}`, `{` + older + `}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			a1, b2, saved := pet(t, c.file)
			wa1, wb2, _ := pet(t, c.without)
			if a1 == nil || !same(a1, wa1) || a1.Stage != "egg" {
				t.Errorf("a1 with the null: %+v, without the entry: %+v", a1, wa1)
			}
			if !same(b2, wb2) {
				t.Errorf("b2 with the null: %+v, without: %+v", b2, wb2)
			}
			if strings.Contains(saved, "null") || strings.Contains(saved, `"a1"`) {
				t.Errorf("the next save keeps the null: %s", saved)
			}
			if strings.Contains(c.file, "Nib") && !strings.Contains(saved, `"name": "Nib"`) {
				t.Errorf("the other pet is lost: %s", saved)
			}
		})
	}
}
