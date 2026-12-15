package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/claude"
	"github.com/brushknight/agents-deck/backend/internal/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// wireDeck runs serve's wiring of the deck's state, up to the stuck rule,
// without starting anything: the jobs stay handed over. On a real deck it
// leaves out Telegram, which reads the login Keychain; a demo runs it
// against a stand-in Bot API that nothing calls.
func wireDeck(t *testing.T, demo bool) *wiring {
	t.Helper()
	home := filepath.Join(t.TempDir(), "made-up home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTSTERM_HOME", home)
	t.Setenv("HOME", filepath.Join(t.TempDir(), "made-up user"))
	t.Setenv("AGENTS_DECK_TELEGRAM_API", "http://127.0.0.1:9")
	tmuxtest.Own(t, "wd")
	limitHit, peerMessage := claude.LimitHit, claude.PeerMessage // a deck's daemon sets both
	t.Cleanup(func() { claude.LimitHit, claude.PeerMessage = limitHit, peerMessage })

	still, fixture, logFile := true, "", filepath.Join(home, "serve.log")
	w := &wiring{demoMode: &demo, still: &still, fixture: &fixture, logFile: &logFile, host: "made-up.local", self: "agentctl"}
	w.begin()
	t.Cleanup(w.cancel)
	if err := w.agents(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.st.Close)
	if err := w.loadWebSession(); err != nil {
		t.Fatal(err)
	}
	w.hatsAndPets()
	w.server()
	w.promptQueue()
	w.wifi()
	w.admin()
	if demo {
		w.telegram()
	}
	w.adminProjects()
	w.linksAndMap()
	w.stuck()
	w.traffic()
	w.cpu()
	if !demo {
		w.slower()
	}
	return w
}

// serve builds one deck model, and every part that reads the deck's state
// reads that one: the server, the admin API and, on a real deck, the daemon.
// A part left without it would show the agents with no hats, accounts,
// projects, limits or other machines.
func TestWiringSharesOneDeckModel(t *testing.T) {
	for _, demo := range []bool{false, true} {
		w := wireDeck(t, demo)
		if w.deckModel == nil {
			t.Fatalf("demo %v: no deck model", demo)
		}
		if w.srv.Deck != w.deckModel {
			t.Errorf("demo %v: the server reads another model", demo)
		}
		if w.adm.Deck != w.deckModel {
			t.Errorf("demo %v: the admin API reads another model", demo)
		}
		if !demo {
			d, ok := w.ctl.(*daemon.Daemon)
			if !ok {
				t.Fatalf("the controller is a %T", w.ctl)
			}
			if d.Deck != w.deckModel {
				t.Error("the daemon reads another model")
			}
		}
	}
}

// serve gives the deck model every source it has: a real deck all of them
// but the notices (Telegram, left out here); a demo all but the limits and
// background mode, which a demo doesn't have.
func TestWiringSetsEveryDeckSource(t *testing.T) {
	for _, demo := range []bool{false, true} {
		w := wireDeck(t, demo)
		m := w.deckModel
		for name, set := range map[string]bool{
			"hats":          m.Hats != nil,
			"accounts":      m.Accounts != nil,
			"pets":          m.Pets != nil,
			"queue counts":  m.Queued != nil,
			"projects":      m.Projects != nil,
			"project index": m.ProjectByID != nil,
			"stuck rule":    m.StuckAfter != nil,
			"limits":        m.Limits != nil || demo,
			"slow":          m.Slow != nil || demo,
			"notices":       m.Notices != nil || !demo,
		} {
			if !set {
				t.Errorf("demo %v: no %s source", demo, name)
			}
		}
		if demo && (m.Limits != nil || m.Slow != nil) {
			t.Errorf("a demo with limits %v or background mode %v", m.Limits, m.Slow)
		}
		// The pets the deck shows are the book that hatches them and saves
		// pets.json; on a real deck the hats are the book that sets them (a
		// demo puts its own hats in front of the book).
		if m.Pets != deck.Pets(w.petBook) || w.petBook == nil {
			t.Errorf("demo %v: the pets source is %T, not the pets book", demo, m.Pets)
		}
		if !demo && (m.Hats != deck.Hats(w.book) || w.book == nil) {
			t.Errorf("the hats source is %T, not the hats book", m.Hats)
		}
		if demo && m.Hats == deck.Hats(w.book) {
			t.Error("a demo's hats source is the bare book: its fleet's own hats are gone")
		}
	}
}
