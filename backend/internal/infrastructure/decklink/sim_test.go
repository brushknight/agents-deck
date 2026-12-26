package decklink

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
)

// `agentctl link sim --fields` reads field groups by name.
func TestSimFields(t *testing.T) {
	f, err := SimFields("tile, prompt,")
	if want := uint32(linkpb.FieldGroup_FIELDS_TILE | linkpb.FieldGroup_FIELDS_PROMPT); err != nil || f != want {
		t.Errorf("tile,prompt: %b %v, want %b", f, err, want)
	}
	if f, err := SimFields("card,numbers"); err != nil || f != uint32(linkpb.FieldGroup_FIELDS_CARD|linkpb.FieldGroup_FIELDS_NUMBERS) {
		t.Errorf("card,numbers: %b %v", f, err)
	}
	if _, err := SimFields("tile,hats"); err == nil {
		t.Error("an unknown group was taken")
	}
}

// The simulated board's typed commands name an agent it has, and say how
// to use them.
func TestSimCommandWords(t *testing.T) {
	b := NewBoard(nil, &linkpb.Hello{Protocol: 1, BoardId: "sim-1"}, 0)
	for _, w := range [][]string{{"focus"}, {"focus", "nobody"}, {"answer", "nobody", "1"}, {"move", "nobody"}, {"fly"}} {
		if err := SimCommand(b, w); err == nil {
			t.Errorf("%v: no error", w)
		}
	}
}
