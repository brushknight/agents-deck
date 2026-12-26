//go:build e2e

// Package e2e runs real agentctl decks side by side on 127.0.0.1 and checks
// what they do together: joining, removing, leaving, a machine that goes
// away and comes back, calls to another machine's agent, and the move of a
// data folder from before onto a newer build. Each deck is its own process
// with its own data folder, home folder, tmux server, ports and CA; they
// meet over the real TLS device listener, as two computers would.
//
// It never touches the real deck: every deck runs under the test guard
// (AGENTSTERM_TEST_GUARD), which refuses the login Keychain and the deck's
// own tmux server; its keys stay in its data folder; its tmux server lives
// under the run's folder (TMUX_TMPDIR), and the tmux first in PATH is a stub
// that refuses any server outside it. Agents are shell agents only, so no
// Claude login is needed.
//
// Run it with `make -C backend e2e`, or:
//
//	cd backend && go test -tags e2e -count=1 -v ./test/e2e
//
// See docs/e2e.md for the flags and how to add a scenario.
package e2e

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

var (
	flagBin    = flag.String("agentctl", os.Getenv("E2E_AGENTCTL"), "the agentctl binary to test (built from this tree when empty)")
	flagDir    = flag.String("dir", os.Getenv("E2E_DIR"), "where the decks' folders go (a new temporary folder when empty)")
	flagBefore = flag.String("before", os.Getenv("E2E_AGENTCTL_BEFORE"), "an agentctl of an earlier build, run first on a data folder by the upgrade scenarios (skipped when empty)")
	flagNoFeed = flag.String("nofeed", os.Getenv("E2E_AGENTCTL_NOFEED"), "an agentctl of a build without the shared feed, for the scenarios where a machine gains it (skipped when empty)")
	flagKeep   = flag.Bool("keep", os.Getenv("E2E_KEEP") != "", "keep the decks' folders after the run")
)

// run is what every test of the run shares.
var run struct {
	root     string // the run's folder: decks, tmux servers, the stub
	bin      string // agentctl
	stubPath string // PATH with the tmux stub first
	stub     string // the tmux stub (AGENTSTERM_TMUX_BIN)
	guard    string // AGENTSTERM_TEST_GUARD, and the decks' .e2e-test-deck
	tmux     string // the real tmux; "" when there is none
	src      string // backend/, for helpers built from this tree
}

func TestMain(m *testing.M) {
	flag.Parse()
	code, err := setup()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		os.Exit(1)
	}
	if code == 0 {
		stopBeforeTimeout()
		code = m.Run()
	}
	cleanupAll()
	switch {
	case *flagKeep:
		fmt.Fprintln(os.Stderr, "e2e: decks kept in", run.root)
	case *flagDir == "":
		_ = os.RemoveAll(run.root)
	} // else: the folder is the caller's (run.sh removes it)
	os.Exit(code)
}

func setup() (int, error) {
	var err error
	run.src, err = filepath.Abs("../..")
	if err != nil {
		return 1, err
	}
	if *flagDir != "" {
		run.root, err = filepath.Abs(*flagDir)
		if err == nil {
			err = os.MkdirAll(run.root, 0o700)
		}
	} else {
		// Short: a deck's socket path must stay under 100 bytes.
		run.root, err = os.MkdirTemp("", "e2e")
	}
	if err != nil {
		return 1, err
	}
	if run.root, err = filepath.EvalSymlinks(run.root); err != nil {
		return 1, err
	}
	run.bin = *flagBin
	if run.bin == "" {
		run.bin = filepath.Join(run.root, "agentctl")
		build := exec.Command("go", "build", "-o", run.bin, "./cmd/agentctl")
		build.Dir, build.Stdout, build.Stderr = run.src, os.Stderr, os.Stderr
		if err := build.Run(); err != nil {
			return 1, fmt.Errorf("building agentctl: %w", err)
		}
	} else if run.bin, err = filepath.Abs(run.bin); err != nil {
		return 1, err
	}
	for _, f := range []*string{flagBefore, flagNoFeed} {
		if *f != "" {
			if *f, err = filepath.Abs(*f); err != nil {
				return 1, err
			}
		}
	}
	if runtime.GOOS == "windows" {
		return 1, fmt.Errorf("the e2e harness runs on macOS and Linux")
	}
	run.tmux, _ = exec.LookPath("tmux")
	var b [6]byte
	_, _ = rand.Read(b[:])
	run.guard = "e2e-" + hex.EncodeToString(b[:])
	if err := writeStub(); err != nil {
		return 1, err
	}
	return 0, nil
}

// writeStub puts a tmux first in PATH that passes a call on to the real
// tmux only when its server lives under the run's folder (TMUX_TMPDIR) and
// the call names it (-L or -S); anything else is refused, so a deck can
// never reach another tmux server, the user's or the real deck's.
func writeStub() error {
	bin := filepath.Join(run.root, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return err
	}
	real := run.tmux
	if real == "" {
		real = "/nonexistent/tmux"
	}
	stub := `#!/bin/sh
# e2e tmux stub: only servers under the run's folder, named the one way the
# deck names them (-L name or -S path, each a word of its own). Before the
# command only -L, -S and -V pass: any other flag (some take a value, such
# as -f) is refused, and so is a path with "..".
root="` + run.root + `"
refuse() { echo "e2e tmux stub: $*" >&2; exit 97; }
case "$TMUX_TMPDIR" in
  "$root"/*) ;;
  *) refuse "TMUX_TMPDIR ($TMUX_TMPDIR) is outside the run's folder" ;;
esac
[ -n "$TMUX" ] && refuse "TMUX is set"
named= expect=
for a in "$@"; do
  if [ -n "$expect" ]; then
    case "$expect" in
      L) case "$a" in */* | *..* | '') refuse "-L $a: a server name, not a path" ;; esac; named=1 ;;
      S) case "$a" in *..*) refuse "-S $a: no .. in the path" ;; "$root"/*) named=1 ;; *) refuse "-S $a is outside the run's folder" ;; esac ;;
    esac
    expect=
    continue
  fi
  case "$a" in
    -L) expect=L ;;
    -S) expect=S ;;
    -V) named=1; break ;;
    -?) refuse "flag $a: the deck only gives -L, -S or -V before the command" ;;
    -*) refuse "joined or bundled flags ($a): give -L or -S and its value as two words" ;;
    *) break ;;
  esac
done
[ -n "$expect" ] && refuse "-$expect without a value"
[ -z "$named" ] && refuse "no -L or -S: $*"
echo "$TMUX_TMPDIR" >> "$root/stub-calls"
exec "` + real + `" "$@"
`
	run.stub = filepath.Join(bin, "tmux")
	if err := os.WriteFile(run.stub, []byte(stub), 0o755); err != nil {
		return err
	}
	run.stubPath = bin + string(os.PathListSeparator) + os.Getenv("PATH")
	return nil
}
