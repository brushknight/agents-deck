package memory

import (
	"slices"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal/terminaltest"
)

func TestTerminalContract(t *testing.T) {
	m := &Terminal{}
	m.Start("a1", " Which database?\n ❯ 1. Postgres")
	m.Start("b1", "the other agent")
	terminaltest.Run(t, terminaltest.Case{
		Term:   m,
		Handle: terminal.Handle{ID: "a1"},
		AnyApp: true, // the daemon's tests use it for any app
		Sent:   func(*testing.T, string) string { return m.Got("a1") },
		Want: map[string]string{
			"type":       "\x1b[200~" + terminaltest.Prompt + "\x1b[201~<Enter>",
			"type-line":  "\x1b[200~" + terminaltest.Line + "\x1b[201~<Enter>",
			"keys":       terminaltest.Key,
			"keys-named": "<Up><Down><Enter>",
			"interrupt":  "<Escape>",
		},
		Screen: " Which database?\n ❯ 1. Postgres",
		Kills:  true,
		Gone:   func(*testing.T) {}, // kill stopped it
		After: func(t *testing.T, ask string) {
			if got := m.Got("b1"); got != "" {
				t.Errorf("%s reached the other agent: %q", ask, got)
			}
		},
	})
	if f := m.Focused(); !slices.Equal(f, []string{"a1"}) {
		t.Errorf("focused %q", f)
	}
}
