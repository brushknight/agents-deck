//go:build !windows

package tmux

import "testing"

// AGENTSTERM_TMUX_BIN counts only under the test guard: a real deck always
// runs the tmux it finds.
func TestBinOverrideOnlyUnderTheGuard(t *testing.T) {
	if got := binFor("/e2e/bin/tmux", true); got != "/e2e/bin/tmux" {
		t.Errorf("guarded: %q", got)
	}
	if got := binFor("/e2e/bin/tmux", false); got == "/e2e/bin/tmux" {
		t.Errorf("unguarded deck ran the named binary")
	}
	if got := binFor("", true); got == "" {
		t.Errorf("no binary")
	}
}
