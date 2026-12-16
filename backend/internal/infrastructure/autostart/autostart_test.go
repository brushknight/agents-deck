package autostart

import (
	"os"
	"path/filepath"
	"testing"
)

// The entry is the app's launcher entry, started in the background, marked
// enabled, readable by everyone (0644, as XDG expects); off removes it.
func TestSet(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(home, "app.desktop")
	os.WriteFile(src, []byte("[Desktop Entry]\nName=agents deck\nExec=/made/up/agents-deck\nX-GNOME-Autostart-enabled=false\n"), 0o600)
	tr := &Tray{Home: home, Sources: []string{filepath.Join(home, "none"), src}}
	if !tr.Available() || tr.Enabled() {
		t.Fatal("before")
	}
	if err := tr.Set(true); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(home, ".config", "autostart", Desktop)
	b, err := os.ReadFile(p)
	if want := "[Desktop Entry]\nName=agents deck\nExec=/made/up/agents-deck --background\nX-GNOME-Autostart-enabled=true\n"; err != nil || string(b) != want {
		t.Errorf("entry:\n%s\n%v", b, err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode: %v", fi.Mode())
	}
	if !tr.Enabled() {
		t.Error("not enabled")
	}
	if err := tr.Set(false); err != nil || tr.Enabled() {
		t.Errorf("off: %v", err)
	}
	if err := tr.Set(false); err != nil {
		t.Errorf("off twice: %v", err)
	}
	var none *Tray
	if none.Available() {
		t.Error("no tray is available")
	}
	if err := (&Tray{Home: home, Sources: []string{filepath.Join(home, "none")}}).Set(true); err == nil {
		t.Error("set without the app")
	}
}
