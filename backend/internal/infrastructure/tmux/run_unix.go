//go:build !windows

package tmux

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// Bin is the tmux binary; launchd's PATH is minimal, so look in the usual places.
var Bin = func() string {
	for _, p := range []string{"/opt/homebrew/bin/tmux", "/usr/local/bin/tmux", "/usr/bin/tmux"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "tmux"
}()

func run(args ...string) (string, error) {
	guard()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, Bin, append([]string{"-L", Socket}, args...)...)
	proc.Tidy(cmd)
	out, err := proc.Timed(cmd, (*exec.Cmd).Output)
	return strings.TrimRight(string(out), "\n"), err
}

// noServer: tmux answered that no server runs on our socket, so no session
// is alive. A stale socket left by a server that died says "no server
// running on ..."; no socket at all says "error connecting to ... (No such
// file or directory)". Any other error (a timeout, tmux that couldn't be
// started, a server that answered with an error) says nothing about the
// sessions.
func noServer(err error) bool {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return false
	}
	msg := string(ee.Stderr)
	return strings.Contains(msg, "no server running on") ||
		strings.Contains(msg, "error connecting to") && strings.Contains(msg, "No such file or directory")
}
