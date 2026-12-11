package main

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/accounts"
	"github.com/brushknight/agents-deck/backend/internal/daemon"
	"github.com/brushknight/agents-deck/backend/internal/demo"
	"github.com/brushknight/agents-deck/backend/internal/hats"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/pets"
	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// agents builds the store and what fills it: a demo fleet, or the daemon
// and its watchers.
func (w *wiring) agents() error {
	demoMode, still, fixture, cfg, host, self := w.demoMode, w.still, w.fixture, w.cfg, w.host, w.self

	var st *store.Store
	var ctl server.Controller
	var countMessages func(*traffic.Log, func() bool) // the real deck only (not a demo)
	var lc server.LocalController
	var fleet *demo.Demo
	var usageEverySession func(bool) error // nil in a demo
	if *demoMode {
		st = store.New("", strings.TrimSuffix(host, ".local")+" (demo)", version)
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
		d.Still = *still
		fleet = d
		go d.Run()
		ctl = d
	} else {
		st = store.New(paths.Agents(), strings.TrimSuffix(host, ".local"), version)
		st.Load()
		d, err := daemon.New(st, cfg.Config, self)
		if err != nil {
			return err
		}
		d.Isolated = paths.Separate()
		if d.Isolated {
			log.Printf("test deck (%s): not watching other apps (Orca, cmux, herdr, Codex, Claude sessions started elsewhere)", paths.Data())
		}
		d.Adopt()
		go d.Run()
		go d.WatchCodex()
		go d.WatchLimits()
		if d.Cfg.UsageEverySession {
			// Accounts added since, and an app that moved, get it too.
			go func() {
				if err := d.UsageEverySession(true); err != nil {
					log.Printf("usage from every session: %v", err)
				}
			}()
		}
		usageEverySession = d.UsageEverySession
		countMessages = d.CountMessages
		go d.WatchOrca()
		go d.WatchHerdr()
		go d.WatchCmux()
		go d.WatchLive()
		ctl, lc = d, d
	}

	w.st, w.ctl, w.countMessages, w.lc, w.fleet, w.usageEverySession = st, ctl, countMessages, lc, fleet, usageEverySession
	return nil
}

// hatsAndPets gives the store each agent's hat, account and pet.
func (w *wiring) hatsAndPets() {
	demoMode, st, fleet := w.demoMode, w.st, w.fleet

	book := &hats.Book{Path: paths.Config()}
	st.Hat = book.For
	if fleet != nil {
		st.Hat = demoHats(fleet, book)
	}
	st.Account = accounts.Of
	// Agent pets (off by default): they eat the agents' tokens.
	petsPath := paths.Pets()
	if *demoMode {
		petsPath = ""
	}
	petBook := pets.Open(petsPath, pets.Settings(paths.Config()))
	st.Pet = petBook.View
	go petBook.Follow(st.Subscribe, func() []pets.Sight {
		var out []pets.Sight
		for _, e := range st.Entries() {
			out = append(out, pets.Sight{ID: e.A.ID, Session: e.SessionID, Tokens: e.A.Tokens, Status: e.A.Status})
		}
		return out
	}, st.Touch, nil)

	w.book, w.petBook = book, petBook
}

// stuck watches for agents stuck longer than the setting.
func (w *wiring) stuck() {
	st, adm := w.st, w.adm

	// Stuck agents: the setting, and a watcher for the time passing.
	st.StuckAfter = adm.StuckAfter
	go st.WatchStuck(context.Background())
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
