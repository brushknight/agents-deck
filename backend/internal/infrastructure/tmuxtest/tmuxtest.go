// Package tmuxtest gives a test a tmux server of its own and ends it, and
// is the one way a test outside internal/infrastructure/tmux ends a tmux server itself. It never
// ends the deck's server: a name that isn't a test's own is refused, so a
// test that lost the line naming its server can't kill the live deck's
// sessions in its cleanup.
package tmuxtest

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// Prefix starts every test's own tmux server name.
const Prefix = "agentsdeck-test-"

// Own points tmux.Socket at a server of this test's own, named for tag and
// this process, and ends that server (by its name, kept here, not by
// whatever tmux.Socket says then) when the test ends. It returns the name.
func Own(t testing.TB, tag string) string {
	t.Helper()
	name := fmt.Sprintf("%s%s%d", Prefix, tag, os.Getpid())
	old := tmux.Socket
	tmux.Socket = name
	t.Cleanup(func() {
		EndServer(t, name)
		tmux.Socket = old
	})
	return name
}

// EndServer ends the tmux server name, which must be a test's own (Prefix).
// Any other name, the deck's default first, fails the test and runs nothing.
func EndServer(t testing.TB, name string) {
	t.Helper()
	if err := check(name); err != nil {
		t.Error(err)
		return
	}
	exec.Command(tmux.Bin, "-L", name, "kill-server").Run() // gone already is fine
}

func check(name string) error {
	if name == tmux.DefaultSocket || !strings.HasPrefix(name, Prefix) || len(name) == len(Prefix) {
		return fmt.Errorf("tmuxtest: refusing to end tmux server %q: a test ends only its own (%s...)", name, Prefix)
	}
	return nil
}
