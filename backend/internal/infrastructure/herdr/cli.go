package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// MachinePrefix marks a "socket" that is a herdr machine, not a socket:
// "machine:<profile id>". The deck reaches the agents on a machine you
// added to herdr (herdr machine add) through the local herdr CLI, `herdr
// --machine <id> …`, which carries each call over herdr's own SSH to that
// machine. herdr's socket API shows only its own server's panes.
const MachinePrefix = "machine:"

// MachineSocket is the "socket" of a herdr machine.
func MachineSocket(id string) string { return MachinePrefix + id }

// MachineOf is the herdr machine a socket names, and whether it names one.
func MachineOf(socket string) (string, bool) {
	id, ok := strings.CutPrefix(socket, MachinePrefix)
	return id, ok && id != ""
}

// The time limits of one CLI call: each is an SSH round trip to the
// machine (herdr's own SSH gives up connecting after 10 s).
const (
	CLIReadTimeout = 10 * time.Second
	CLISendTimeout = 15 * time.Second
)

// CLIClient talks to the herdr server on one of herdr's saved machines,
// through the local herdr CLI. Each call runs `herdr --machine <id> …`: the
// binary with arguments only (no shell), stdin closed, and a time limit.
// Text sent to a pane is one argument; herdr passes it on in its JSON API,
// never in the SSH command line.
type CLIClient struct {
	Bin     string // the herdr binary (Bin)
	Machine string // the saved machine's profile id
	// Timeout overrides both limits (tests); 0: CLIReadTimeout for reads,
	// CLISendTimeout for sends.
	Timeout time.Duration
	// Ctx bounds every call too: once it ends, a running herdr (and the
	// ssh under it) is killed. nil: context.Background (a send the deck
	// starts runs to its own limit).
	Ctx context.Context
}

// run runs one herdr command against the machine and returns its output.
func (c CLIClient) run(limit time.Duration, args ...string) ([]byte, error) {
	return c.exec(limit, "herdr --machine "+c.Machine+" "+args[0], append([]string{"--machine", c.Machine}, args...))
}

// local runs one herdr command on this computer (no --machine).
func (c CLIClient) local(limit time.Duration, args ...string) ([]byte, error) {
	return c.exec(limit, "herdr "+args[0]+" "+args[1], args)
}

// exec runs the binary with argv only, stdin closed, within limit; what
// names the call in errors. A failure gives stderr's first line.
func (c CLIClient) exec(limit time.Duration, what string, argv []string) ([]byte, error) {
	if c.Bin == "" {
		return nil, errors.New("herdr isn't installed here: the herdr command wasn't found")
	}
	if c.Timeout > 0 {
		limit = c.Timeout
	}
	parent := c.Ctx
	if parent == nil {
		parent = context.Background()
	}
	if err := parent.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Bin, argv...)
	cmd.Stdin = nil // /dev/null: nothing can wait on a password prompt
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	proc.Tidy(cmd)
	out, err := proc.Timed(cmd, (*exec.Cmd).Output)
	switch {
	case err == nil:
		return out, nil
	case parent.Err() != nil:
		return nil, fmt.Errorf("%s: %w", what, parent.Err())
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%s: no answer within %s", what, limit)
	}
	if line := firstLine(stderr.String()); line != "" {
		return nil, fmt.Errorf("%s: %s", what, line)
	}
	return nil, fmt.Errorf("%s: %v", what, err)
}

// firstLine is the first line of s that isn't blank, at most 300 bytes. A
// JSON error from herdr ({"error":{"message":…}}) gives its message.
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		var r reply
		if json.Unmarshal([]byte(l), &r) == nil && r.Error != nil && r.Error.Message != "" {
			l = r.Error.Message
		}
		if len(l) > 300 {
			l = l[:300]
		}
		return l
	}
	return ""
}

// Read takes a snapshot of the machine's herdr server (api snapshot).
func (c CLIClient) Read() (Snapshot, error) {
	out, err := c.run(CLIReadTimeout, "api", "snapshot")
	if err != nil {
		return Snapshot{}, err
	}
	var r reply
	if err := json.Unmarshal(bytes.TrimSpace(out), &r); err != nil {
		return Snapshot{}, fmt.Errorf("herdr --machine %s api snapshot: %v", c.Machine, err)
	}
	if r.Error != nil {
		return Snapshot{}, fmt.Errorf("herdr --machine %s api snapshot: %s", c.Machine, r.Error.Message)
	}
	var s struct {
		Snapshot Snapshot `json:"snapshot"`
	}
	if r.Result == nil {
		return Snapshot{}, fmt.Errorf("herdr --machine %s api snapshot: no result", c.Machine)
	}
	if err := json.Unmarshal(r.Result, &s); err != nil {
		return Snapshot{}, fmt.Errorf("herdr --machine %s api snapshot: %v", c.Machine, err)
	}
	return s.Snapshot, nil
}

// PID is 0: the agent's process runs on the other machine.
func (CLIClient) PID(string) int { return 0 }

// Screen is the pane's visible screen as text (pane read).
func (c CLIClient) Screen(pane string) (string, error) {
	out, err := c.run(CLIReadTimeout, "pane", "read", pane, "--source", "visible")
	return string(out), err
}

// SendText types text into a pane (pane send-text): the text is one
// argument, newlines and quotes included.
func (c CLIClient) SendText(pane, text string) error {
	_, err := c.run(CLISendTimeout, "pane", "send-text", pane, text)
	return err
}

// SendKeys presses keys in a pane (pane send-keys).
func (c CLIClient) SendKeys(pane string, keys ...string) error {
	_, err := c.run(CLISendTimeout, append([]string{"pane", "send-keys", pane}, keys...)...)
	return err
}

// Focus shows the agent's pane in herdr there (agent focus), which marks a
// finished turn seen.
func (c CLIClient) Focus(pane string) error {
	_, err := c.run(CLISendTimeout, "agent", "focus", pane)
	return err
}
