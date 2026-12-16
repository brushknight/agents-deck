package store

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// What every screen gets of a Telegram prompt (the snapshot's lastPrompt)
// names its files without a path; the agent got the full paths.
func TestTelegramPromptShownWithoutPaths(t *testing.T) {
	home := filepath.Join(t.TempDir(), "someone", "agents deck")
	t.Setenv("AGENTSTERM_HOME", home)
	s := New(nil, "test", "0")
	s.Telegram = filepath.Join(home, "telegram")
	e := &sessions.Entry{A: model.Agent{ID: "k3f9a2", Status: model.Idle}}
	s.Add(e)
	prompt := "[Telegram] 1 message, 1 file 1. 26 Nov 2026 14:58: the logs " +
		"file: " + filepath.Join(home, "telegram", "default", "inbox", "2026-11-26", "145800-7", "01-payments-1105.log")
	s.Update("k3f9a2", func(e *sessions.Entry) bool { e.A.LastPrompt = prompt; return true })
	for _, a := range snapshotOf(s).Agents {
		if a.ID != "k3f9a2" {
			continue
		}
		if !strings.HasSuffix(a.LastPrompt, "file: 01-payments-1105.log") || strings.Contains(a.LastPrompt, "/") {
			t.Fatalf("lastPrompt %q", a.LastPrompt)
		}
		return
	}
	t.Fatal("agent not in the snapshot")
}
