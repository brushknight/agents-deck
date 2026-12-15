package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pets"
)

// Pets read their settings from config.json, but not from a broken one:
// then they run on their defaults.
func TestPetsNotHalfReadFromABrokenConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"pets": {"on": false, "firstLevel": 5000, "step": 3}, "deviceAddr": 7341}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file := configfile.At(path)
	read := petSettings(file, pets.Settings(path))
	if read() == pets.Defaults() {
		t.Fatal("the test file reads as the defaults")
	}
	file.MarkBroken(errors.New("deviceAddr: not a string"))
	if got := read(); got != pets.Defaults() {
		t.Errorf("a broken file: pets %+v, want the defaults", got)
	}
}
