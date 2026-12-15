package tmux

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
)

// ClearLine and Backspace reach the agent as the bytes a person's Ctrl-E,
// Ctrl-U and Backspace send.
func TestClearLineKeys(t *testing.T) {
	if _, err := exec.LookPath(Bin); err != nil {
		t.Skip("no tmux")
	}
	ownServer(t)
	keys := startShell(t, "agent", "ready")
	if err := (Adapter{}).Send(terminal.Handle{ID: "agent"}, "", terminal.ClearLine, terminal.Backspace); err != nil {
		t.Fatal(err)
	}
	want := "\x05\x15\x7f"
	var got []byte
	for deadline := time.Now().Add(5 * time.Second); len(got) < len(want) && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		got, _ = os.ReadFile(keys)
	}
	if string(got) != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// In a real line editor (bash's readline), text left on the line before a
// prompt is gone once ClearLine is pressed: the line read is the prompt
// alone. Without it, the two run together, which is what a put-back prompt
// did before.
func TestClearLineInALineEditor(t *testing.T) {
	if _, err := exec.LookPath(Bin); err != nil {
		t.Skip("no tmux")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	ownServer(t)
	for _, c := range []struct {
		name  string
		clear bool
		want  string
	}{
		{"cleared", true, "new prompt"},
		{"not cleared", false, "old textnew prompt"},
	} {
		dir := t.TempDir()
		out := filepath.Join(dir, "line")
		name := "ed-" + strings.ReplaceAll(c.name, " ", "-")
		script := `(sleep 120; kill $$) & PS1='> '; echo editor ready; read -e -r -p '> ' line; printf '%s' "$line" > '` + out + `'; sleep 30`
		if err := NewSession(name, dir, nil, []string{bash, "--norc", "--noprofile", "-c", script}); err != nil {
			t.Fatal(err)
		}
		h, a := terminal.Handle{ID: name}, Adapter{}
		waitScreen(t, name, "editor ready")
		if err := a.Send(h, "old text"); err != nil {
			t.Fatal(err)
		}
		waitScreen(t, name, "> old text")
		if c.clear {
			if err := a.Send(h, "", terminal.ClearLine); err != nil {
				t.Fatal(err)
			}
		}
		if err := a.Paste(h, "new prompt"); err != nil {
			t.Fatal(err)
		}
		if err := a.Send(h, "", terminal.Enter); err != nil {
			t.Fatal(err)
		}
		var got []byte
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			// The shell creates the file, then writes the line: wait for the line.
			if got, err = os.ReadFile(out); err == nil && len(got) > 0 {
				break
			}
		}
		if string(got) != c.want {
			t.Errorf("%s: read %q, want %q", c.name, got, c.want)
		}
	}
}

// waitScreen waits up to 5 s for text on the session's screen.
func waitScreen(t *testing.T, name, text string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if strings.Contains(Capture(name, 0), text) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited 5 s for %q on %s:\n%s", text, name, Capture(name, 0))
		}
	}
}
