package app

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	hatsrule "github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/demo"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// AgentsDeps is what the agents module needs: the flags and config.json.
type AgentsDeps struct {
	Demo, Still bool
	Fixture     string
	Daemon      daemon.Config
	Host, Self  string
	Version     string
}

// AgentsModule is the store and what fills it: a demo fleet, or the daemon
// and its watchers.
type AgentsModule struct {
	Store *store.Store
	// Deck is the state every screen reads; each module hands it its source.
	// On a real deck it has the daemon's limits.
	Deck *deck.Model
	Ctl  controller.Controller
	// CountMessages counts messages between Claude sessions (the real deck
	// only, not a demo).
	CountMessages func(*traffic.Log, func() bool)
	// Local is the daemon (nil in a demo).
	Local controller.LocalController
	// Fleet is the demo fleet (nil on a real deck).
	Fleet *demo.Demo
	// UsageEverySession is the daemon's (nil in a demo).
	UsageEverySession func(bool) error
}

// NewAgentsModule builds the store and what fills it: a demo fleet, or the
// daemon and its watchers. On an error the module has no store (nothing to
// save on the stop that follows).
func NewAgentsModule(r *runner, d AgentsDeps) (*AgentsModule, error) {
	m := &AgentsModule{}
	if d.Demo {
		// The demo deck keeps its agents in memory, never in agents.json.
		st := store.New(&memory.Agents{}, strings.TrimSuffix(d.Host, ".local")+" (demo)", d.Version)
		r.onStop(st.Close) // its saver ends with the app (the last Flush still saves)
		st.Telegram = paths.Telegram()
		var fleet *demo.Demo
		var err error
		if d.Fixture != "" {
			fleet, err = demo.LoadFile(st, d.Fixture) // only the dataset's fleet
		} else {
			fleet, err = demo.Load(st)
		}
		if err != nil {
			return m, err
		}
		if fleet.Name != "" {
			st.Name = fleet.Name // the dataset names the deck
		}
		m.Store, m.Deck = st, deck.New(st)
		fleet.Still = d.Still
		m.Fleet = fleet
		r.run("demo fleet", fleet.Run)
		m.Ctl = fleet
		return m, nil
	}
	st := store.New(filestore.AgentFile{Path: paths.Agents()}, strings.TrimSuffix(d.Host, ".local"), d.Version)
	st.Telegram = paths.Telegram()
	st.Load()
	daemon.Files = filestore.JSON{} // history.json, watched.json, offdeck.json
	dmn, err := daemon.New(st, d.Daemon, d.Self)
	if err != nil {
		return m, err
	}
	dm := deck.New(st)
	dm.Limits = deck.LimitsFunc(dmn.LimitsState)
	dmn.Deck = dm
	dmn.Isolated = paths.Separate()
	if dmn.Isolated {
		log.Printf("test deck (%s): not watching other apps (Orca, cmux, herdr, Codex, Claude sessions started elsewhere)", paths.Data())
	}
	dmn.Adopt()      // agents lost with the tmux server: AutoRestores brings them back
	dmn.SweepMoves() // a handover cut short by a crash leaves only staged files: they go
	r.run("agents", dmn.Run)
	r.run("auto-restore", dmn.AutoRestores)
	r.run("codex", dmn.WatchCodex)
	r.run("limits", dmn.WatchLimits)
	if dmn.Cfg.UsageEverySession {
		// Accounts added since, and an app that moved, get it too.
		r.run("usage from every session", func(context.Context) {
			if err := dmn.UsageEverySession(true); err != nil {
				log.Printf("usage from every session: %v", err)
			}
		})
	}
	m.UsageEverySession = dmn.UsageEverySession
	m.CountMessages = dmn.CountMessages
	r.run("orca", dmn.WatchOrca)
	r.run("herdr", dmn.WatchHerdr)
	r.run("cmux", dmn.WatchCmux)
	r.run("claude sessions", dmn.WatchLive)
	m.Store, m.Deck, m.Ctl, m.Local = st, dm, dmn, dmn
	return m, nil
}

func (a *App) wireAgents() error {
	c := a.cfg
	m, err := NewAgentsModule(&a.runner, AgentsDeps{Demo: c.Demo, Still: c.Still, Fixture: c.Fixture, Daemon: c.Daemon,
		Host: c.Host, Self: c.Self, Version: c.Version})
	a.agents = m
	return err
}

// watchStuck watches for agents stuck longer than the setting (the admin
// API's): it sets the deck's stuck rule.
func (m *AgentsModule) watchStuck(r *runner, adm *admin.Admin) {
	// Stuck agents: the setting, and a watcher for the time passing.
	m.Deck.StuckAfter = adm
	r.run("stuck agents", m.Deck.WatchStuck)
}

func (a *App) wireStuck() { a.agents.watchStuck(&a.runner, a.admin.Admin) }

// demoHats gives a demo agent its hat: one picked by hand on a screen, else
// the one its dataset names, else the usual one for its folder.
func demoHats(d *demo.Demo, book *hats.Book) func(cwd string) *model.Hat {
	return func(cwd string) *model.Hat {
		if _, byHand := book.Overrides()[hatsrule.Clean(cwd)]; !byHand {
			if h := d.Hat(cwd); h != nil {
				return h
			}
		}
		return book.For(cwd)
	}
}

// demoLocal lets the CLI talk to a demo daemon (no hooks, no create).
type demoLocal struct{ controller.Controller }

func (demoLocal) Hook(string, []byte) error { return nil }
func (demoLocal) Create(controller.CreateOpts) (string, error) {
	return "", errors.New("demo mode: agents can't be created")
}
func (demoLocal) ResumeSession(string, string, string) (string, error) {
	return "", errors.New("demo mode: no history")
}
func (demoLocal) HistoryJSON() any { return []any{} }
