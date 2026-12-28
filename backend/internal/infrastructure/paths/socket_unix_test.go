//go:build !windows

package paths

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// longHome makes Data() too long for a socket, so Socket falls back.
func longHome(t *testing.T) {
	t.Helper()
	t.Setenv("AGENTSTERM_HOME", filepath.Join(t.TempDir(), strings.Repeat("d", 120)))
}

func shared(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0o1777); err != nil { // like /tmp
		t.Fatal(err)
	}
	return d
}

// With a shared temp folder (Linux's /tmp) and no XDG_RUNTIME_DIR, the
// socket goes in a 0700 folder of its own there, never in the shared one.
func TestSocketNeverInASharedFolder(t *testing.T) {
	longHome(t)
	tmp := shared(t)
	t.Setenv("TMPDIR", tmp)
	t.Setenv("XDG_RUNTIME_DIR", "")
	s := Socket()
	dir := filepath.Dir(s)
	if dir == tmp || !strings.HasPrefix(filepath.Base(dir), "agents-deck-") {
		t.Fatalf("socket %s: not in a folder of its own", s)
	}
	if err := OwnDir(dir, 0o077); err != nil {
		t.Fatal(err)
	}
}

func TestSocketUsesXDGRuntimeDir(t *testing.T) {
	longHome(t)
	t.Setenv("TMPDIR", shared(t))
	xdg := t.TempDir()
	if err := os.Chmod(xdg, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	if s := Socket(); filepath.Dir(s) != xdg {
		t.Fatalf("socket %s: want it in XDG_RUNTIME_DIR %s", s, xdg)
	}
}

// A folder of its name that someone else made open (or a symlink) is not
// used: Socket stays in Data(), and the daemon refuses to start there.
func TestSocketRefusesASquattedFolder(t *testing.T) {
	longHome(t)
	tmp := shared(t)
	t.Setenv("TMPDIR", tmp)
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(tmp, "nothing"))
	squat := filepath.Join(tmp, filepathBase())
	if err := os.Symlink(t.TempDir(), squat); err != nil {
		t.Fatal(err)
	}
	if s := Socket(); filepath.Dir(s) != Data() {
		t.Fatalf("socket %s: a symlinked folder was used", s)
	}
}

func filepathBase() string { return fmt.Sprintf("agents-deck-%d", os.Getuid()) }

func TestOwnDir(t *testing.T) {
	d := t.TempDir()
	_ = os.Chmod(d, 0o700)
	if err := OwnDir(d, 0o077); err != nil {
		t.Fatalf("own 0700 folder: %v", err)
	}
	_ = os.Chmod(d, 0o770)
	if OwnDir(d, 0o077) == nil || OwnDir(d, 0o022) == nil {
		t.Fatal("a group-writable folder passed")
	}
	_ = os.Chmod(d, 0o755)
	if OwnDir(d, 0o022) != nil || OwnDir(d, 0o077) == nil {
		t.Fatal("0755: passes no-write, fails private")
	}
	f := filepath.Join(d, "f")
	_ = os.WriteFile(f, nil, 0o600)
	if OwnDir(f, 0) == nil {
		t.Fatal("a file passed as a folder")
	}
}

// The service ran without XDG_RUNTIME_DIR (started from cron, say) and put
// its socket in its own folder in the temp folder; a shell with one (a
// login session) picks another path but still finds the service there.
func TestFindSocketLooksInTheServicesFolder(t *testing.T) {
	short := func(p string) string {
		d, err := os.MkdirTemp("", p) // short: a socket path has a length limit
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(d) })
		return d
	}
	longHome(t)
	tmp := short("t")
	if err := os.Chmod(tmp, 0o1777); err != nil { // shared, like /tmp
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	t.Setenv("XDG_RUNTIME_DIR", "")
	served := Socket() // the service's choice: tmp/agents-deck-<uid>
	if len(served) >= 104 {
		t.Skipf("the temp folder's path is too long for a socket here: %s", served)
	}
	l, err := net.Listen("unix", served)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	xdg := short("x")
	_ = os.Chmod(xdg, 0o700)
	t.Setenv("XDG_RUNTIME_DIR", xdg) // the shell's environment
	if Socket() == served {
		t.Fatalf("the shell's Socket() should differ: %s", served)
	}
	if got := FindSocket(); got != served {
		t.Fatalf("FindSocket = %s, want the service's %s", got, served)
	}
	l.Close()
	if got := FindSocket(); got != Socket() {
		t.Fatalf("with nothing listening FindSocket = %s, want Socket() %s", got, Socket())
	}
}
