package daemon

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// failingTmux points tmux at a script that answers every call on stderr with
// msg and exit status 1. The real tmux never runs.
func failingTmux(t *testing.T, msg string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho '"+msg+"' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	oldBin, oldSocket := tmux.Bin, tmux.Socket
	tmux.Bin, tmux.Socket = bin, "agentsdeck-test-listanswers"+strconv.Itoa(os.Getpid())
	t.Cleanup(func() { tmux.Bin, tmux.Socket = oldBin, oldSocket })
}

// The launcher's List tells a server that isn't running (a real answer: no
// sessions) from a listing that failed (nothing known), which Adopt waits on.
func TestTmuxServerListAnswers(t *testing.T) {
	var s tmuxServer
	failingTmux(t, "no server running on /made-up/tmux-501/sock")
	if live, running, err := s.List(); err != nil || running || len(live) != 0 {
		t.Errorf("no server: %v %v %v", live, running, err)
	}
	failingTmux(t, "error connecting to /made-up/tmux-501/sock (No such file or directory)")
	if live, running, err := s.List(); err != nil || running || len(live) != 0 {
		t.Errorf("no socket: %v %v %v", live, running, err)
	}
	failingTmux(t, "lost server")
	if _, _, err := s.List(); err == nil {
		t.Error("a listing that failed is a real answer")
	}
}
