package main

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/daemon"
	"github.com/brushknight/agents-deck/backend/internal/demo"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// agents builds the store and what fills it: a demo fleet, or the daemon
// and its watchers.
// needs: the flags, cfg, host, self
// sets: st, deckModel (deckModel.Limits on a real deck), ctl, countMessages, lc, fleet, usageEverySession
func (w *wiring) agents() error {
	demoMode, still, fixture, cfg, host, self := w.demoMode, w.still, w.fixture, w.cfg, w.host, w.self

	var st *store.Store
	var dm *deck.Model
	var ctl server.Controller
	var countMessages func(*traffic.Log, func() bool) // the real deck only (not a demo)
	var lc server.LocalController
	var fleet *demo.Demo
	var usageEverySession func(bool) error // nil in a demo
	if *demoMode {
		// The demo deck keeps its agents in memory, never in agents.json.
		st = store.New(&memory.Agents{}, strings.TrimSuffix(host, ".local")+" (demo)", version)
		w.onStop(st.Close) // its saver ends with serve (the last Flush still saves)
		st.Telegram = paths.Telegram()
		var d *demo.Demo
		var err error
		if *fixture != "" {
			d, err = demo.LoadFile(st, *fixture) // only the dataset's fleet
		} else {
			d, err = demo.Load(st)
		}
		if err != nil {
			return err
		}
		if d.Name != "" {
			st.Name = d.Name // the dataset names the deck
		}
		dm = deck.New(st)
		d.Still = *still
		fleet = d
		w.run("demo fleet", d.Run)
		ctl = d
	} else {
		st = store.New(filestore.AgentFile{Path: paths.Agents()}, strings.TrimSuffix(host, ".local"), version)
		st.Telegram = paths.Telegram()
		st.Load()
		daemon.Files = filestore.JSON{} // history.json, watched.json, offdeck.json
		d, err := daemon.New(st, cfg.Config, self)
		if err != nil {
			return err
		}
		dm = deck.New(st)
		dm.Limits = deck.LimitsFunc(d.LimitsState)
		d.Deck = dm
		d.Isolated = paths.Separate()
		if d.Isolated {
			log.Printf("test deck (%s): not watching other apps (Orca, cmux, herdr, Codex, Claude sessions started elsewhere)", paths.Data())
		}
		d.Adopt() // agents lost with the tmux server: AutoRestores brings them back
		w.run("agents", d.Run)
		w.run("auto-restore", d.AutoRestores)
		w.run("codex", d.WatchCodex)
		w.run("limits", d.WatchLimits)
		if d.Cfg.UsageEverySession {
			// Accounts added since, and an app that moved, get it too.
			w.run("usage from every session", func(context.Context) {
				if err := d.UsageEverySession(true); err != nil {
					log.Printf("usage from every session: %v", err)
				}
			})
		}
		usageEverySession = d.UsageEverySession
		countMessages = d.CountMessages
		w.run("orca", d.WatchOrca)
		w.run("herdr", d.WatchHerdr)
		w.run("cmux", d.WatchCmux)
		w.run("claude sessions", d.WatchLive)
		ctl, lc = d, d
	}

	w.st, w.deckModel, w.ctl, w.countMessages, w.lc, w.fleet, w.usageEverySession = st, dm, ctl, countMessages, lc, fleet, usageEverySession
	return nil
}

// stuck watches for agents stuck longer than the setting.
// needs: deckModel, adm
// sets: deckModel.StuckAfter
func (w *wiring) stuck() {
	dm, adm := w.deckModel, w.adm

	// Stuck agents: the setting, and a watcher for the time passing.
	dm.StuckAfter = adm
	w.run("stuck agents", dm.WatchStuck)
}

// demoHats gives a demo agent its hat: one picked by hand on a screen, else
// the one its dataset names, else the usual one for its folder.
func demoHats(d *demo.Demo, book *hats.Book) func(cwd string) *model.Hat {
	return func(cwd string) *model.Hat {
		if _, byHand := book.Overrides()[hats.Clean(cwd)]; !byHand {
			if h := d.Hat(cwd); h != nil {
				return h
			}
		}
		return book.For(cwd)
	}
}

// demoLocal lets the CLI talk to a demo daemon (no hooks, no create).
type demoLocal struct{ server.Controller }

func (demoLocal) Hook(string, []byte) error { return nil }
func (demoLocal) Create(server.CreateOpts) (string, error) {
	return "", errors.New("demo mode: agents can't be created")
}
func (demoLocal) ResumeSession(string, string, string) (string, error) {
	return "", errors.New("demo mode: no history")
}
func (demoLocal) HistoryJSON() any { return []any{} }
