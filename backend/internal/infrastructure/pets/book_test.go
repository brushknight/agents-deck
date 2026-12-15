package pets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A hatch is saved at once: pets.json has the name before any later save,
// so a stop right after it keeps the pet.
func TestHatchSavesAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pets.json")
	r := newRig(t, path)
	r.eat(60_000)
	if err := r.b.Save(); err != nil {
		t.Fatal(err)
	}
	r.hatch()
	raw, err := os.ReadFile(path)
	if name := r.view().Name; err != nil || name == "" || !strings.Contains(string(raw), `"name": "`+name+`"`) {
		t.Errorf("pets.json after the hatch (%v): %s", err, raw)
	}
}
