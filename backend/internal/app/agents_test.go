package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// The store the wiring builds knows the Telegram folder, on a real deck and
// in a demo: a prompt naming a file Telegram saved shows its name only, not
// where it is on this computer.
func TestAgentsStoreShowsTelegramFilesByName(t *testing.T) {
	for _, c := range []struct {
		name string
		demo bool
	}{{"deck", false}, {"demo", true}} {
		t.Run(c.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "someone", "agents deck")
			if err := os.MkdirAll(home, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AGENTSTERM_HOME", home)
			tmuxtest.Own(t, "wa")
			limitHit, peerMessage := claude.LimitHit, claude.PeerMessage // a deck's daemon sets both
			t.Cleanup(func() { claude.LimitHit, claude.PeerMessage = limitHit, peerMessage })

			w := &App{cfg: Config{Demo: c.demo, Still: true, Host: "made-up.local", Self: "agentctl"}}
			w.begin()
			t.Cleanup(w.cancel) // nothing was started: the jobs stay handed over
			if err := w.wireAgents(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(w.agents.Store.Close)

			w.agents.Store.Add(&sessions.Entry{A: model.Agent{ID: "t3l9qx", Status: model.Idle}})
			prompt := "[Telegram] 1 message, 1 file 1. 26 Nov 2026 14:58: the logs file: " +
				filepath.Join(home, "telegram", "default", "inbox", "2026-11-26", "145800-7", "01-payments-1105.log")
			w.agents.Store.Update("t3l9qx", func(e *sessions.Entry) bool { e.A.LastPrompt = prompt; return true })
			for _, a := range w.agents.Deck.Snapshot().Agents {
				if a.ID != "t3l9qx" {
					continue
				}
				if !strings.HasSuffix(a.LastPrompt, "file: 01-payments-1105.log") || strings.Contains(a.LastPrompt, home) {
					t.Fatalf("lastPrompt %q", a.LastPrompt)
				}
				return
			}
			t.Fatal("agent not in the snapshot")
		})
	}
}
