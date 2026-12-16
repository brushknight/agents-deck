package clilink

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/clilink"
)

// The link goes in and out of Dir, and a file it didn't make stays.
func TestSet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the installer puts agentctl in place on Windows")
	}
	t.Setenv("PATH", t.TempDir()) // no other agentctl in PATH
	dir := filepath.Join(t.TempDir(), "made-up", "bin")
	exe := filepath.Join(t.TempDir(), "agentctl")
	l := Link{Dir: dir, Exe: exe}
	link := filepath.Join(dir, "agentctl")

	if st := l.State(); st != (clilink.State{CanChange: true}) {
		t.Errorf("before: %+v", st)
	}
	if err := l.Set(false); err != nil {
		t.Errorf("remove with nothing there: %v", err)
	}
	if err := l.Set(true); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(link); err != nil || to != exe {
		t.Fatalf("link: %s %v", to, err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o755 {
		t.Errorf("folder mode: %v", fi.Mode())
	}
	if st := l.State(); st != (clilink.State{Installed: true, Path: link, CanChange: true}) {
		t.Errorf("after: %+v", st)
	}
	if err := l.Set(true); err != nil {
		t.Errorf("again: %v", err)
	}
	if err := l.Set(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}

	// Another agentctl's link, and a file: both stay.
	other := filepath.Join(t.TempDir(), "agentctl")
	os.Symlink(other, link)
	var way *clilink.InTheWay
	if err := l.Set(false); !errors.As(err, &way) || err.Error() != link+" points to another agentctl: it stays" {
		t.Errorf("remove another's: %v", err)
	}
	if err := l.Set(true); !errors.As(err, &way) || err.Error() != link+" is already there and isn't this agentctl: remove it first" {
		t.Errorf("over another's: %v", err)
	}
	if to, _ := os.Readlink(link); to != other {
		t.Errorf("another's link changed: %s", to)
	}
	if st := l.State(); st != (clilink.State{Installed: true, Path: link}) {
		t.Errorf("another's: %+v", st)
	}
	os.Remove(link)
	os.WriteFile(link, []byte("a script"), 0o755)
	if err := l.Set(true); !errors.As(err, &way) {
		t.Errorf("over a file: %v", err)
	}
	if st := l.State(); st != (clilink.State{}) {
		t.Errorf("a file: %+v", st)
	}
}

// Without a folder or an agentctl to link to, nothing changes.
func TestNotHere(t *testing.T) {
	for _, l := range []Link{{Exe: "/made/up/agentctl"}, {Dir: t.TempDir()}} {
		if err := l.Set(true); !errors.Is(err, clilink.ErrNotHere) {
			t.Errorf("%+v: %v", l, err)
		}
		if err := l.Set(false); !errors.Is(err, clilink.ErrNotHere) {
			t.Errorf("%+v: %v", l, err)
		}
		if l.State().CanChange {
			t.Errorf("%+v can change", l)
		}
	}
}
