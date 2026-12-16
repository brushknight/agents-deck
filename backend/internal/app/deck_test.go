package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// wireDeck runs the app's wiring of the deck's state, up to the stuck
// rule, without starting anything: the jobs stay handed over. On a real
// deck it leaves out Telegram, which reads the login Keychain; a demo runs
// it against a stand-in Bot API that nothing calls.
func wireDeck(t *testing.T, demo bool) *App {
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

	a := &App{cfg: Config{Demo: demo, Still: true, LogFile: filepath.Join(home, "serve.log"), Host: "made-up.local", Self: "agentctl", Version: "dev"}}
	a.begin()
	t.Cleanup(a.cancel)
	if err := a.wireAgents(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.agents.Store.Close)
	session, err := loadWebSession()
	if err != nil {
		t.Fatal(err)
	}
	a.wireHats()
	a.wireWeb(session)
	a.wireQueue()
	a.wireWifi()
	a.wireAdmin()
	if demo {
		a.wireTelegram()
	}
	a.wireProjects()
	a.wireMap()
	a.wireStuck()
	a.wireTraffic()
	a.wireCPU()
	if !demo {
		a.wireSlower()
	}
	return a
}

// The app builds one deck model, and every part that reads the deck's state
// reads that one: the server, the admin API and, on a real deck, the daemon.
// A part left without it would show the agents with no hats, accounts,
// projects, limits or other machines.
func TestWiringSharesOneDeckModel(t *testing.T) {
	for _, demo := range []bool{false, true} {
		w := wireDeck(t, demo)
		if w.agents.Deck == nil {
			t.Fatalf("demo %v: no deck model", demo)
		}
		if w.web.Server.Deck != w.agents.Deck {
			t.Errorf("demo %v: the server reads another model", demo)
		}
		if w.admin.Admin.Deck != w.agents.Deck {
			t.Errorf("demo %v: the admin API reads another model", demo)
		}
		if !demo {
			d, ok := w.agents.Ctl.(*daemon.Daemon)
			if !ok {
				t.Fatalf("the controller is a %T", w.agents.Ctl)
			}
			if d.Deck != w.agents.Deck {
				t.Error("the daemon reads another model")
			}
		}
	}
}

// The app gives the deck model every source it has: a real deck all of them
// but the notices (Telegram, left out here); a demo all but the limits and
// background mode, which a demo doesn't have.
func TestWiringSetsEveryDeckSource(t *testing.T) {
	for _, demo := range []bool{false, true} {
		w := wireDeck(t, demo)
		m := w.agents.Deck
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
		if m.Pets != deck.Pets(w.hats.Pets) || w.hats.Pets == nil {
			t.Errorf("demo %v: the pets source is %T, not the pets book", demo, m.Pets)
		}
		if !demo && (m.Hats != deck.Hats(w.hats.Book) || w.hats.Book == nil) {
			t.Errorf("the hats source is %T, not the hats book", m.Hats)
		}
		if demo && m.Hats == deck.Hats(w.hats.Book) {
			t.Error("a demo's hats source is the bare book: its fleet's own hats are gone")
		}
	}
}
