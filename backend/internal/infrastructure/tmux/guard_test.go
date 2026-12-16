//go:build !windows

package tmux

import (
	"strings"
	"testing"
)

// A test that would reach the deck's own tmux server panics before tmux
// runs, whatever the command: tests use a server of their own.
func TestGuardKeepsTestsOffTheDecksServer(t *testing.T) {
	old := Socket
	Socket = DefaultSocket
	defer func() { Socket = old }()
	for name, f := range map[string]func(){
		"run":    func() { run("list-sessions") },
		"attach": func() { AttachArgv("a-k3f9a2") },
	} {
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(r.(string), "the deck's own tmux server") {
					t.Errorf("%s: %v", name, r)
				}
			}()
			f()
		}()
	}
}
