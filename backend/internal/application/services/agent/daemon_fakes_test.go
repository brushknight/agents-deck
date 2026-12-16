package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/launcher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// Daemon is the daemon as the restart and restore tests that moved here
// from it know it: a store, the agents' locks, and the Lifecycle over them,
// built on first use as the daemon builds its own, with the stand-ins below
// for tmux and the login shell.
type Daemon struct {
	Store *store.Store
	Deck  *deck.Model // nil: the store's agents with no other source

	agents agentlock.Locks
	once   sync.Once
	life   *Lifecycle
}

func (d *Daemon) lifecycle() *Lifecycle {
	d.once.Do(func() {
		d.life = &Lifecycle{Store: d.Store, Locks: &d.agents, Server: standInServer{}, Commands: standInCommands{},
			State: d.state, Now: time.Now, AutoRestore: restoreSettingAuto, Watched: func(sessions.Entry) error { return errWatched }}
	})
	return d.life
}

func (d *Daemon) Restart(id string, force, dry bool) model.RestartResult {
	return d.lifecycle().Restart(id, force, dry)
}
func (d *Daemon) RestartIdle(dry bool) []model.RestartResult { return d.lifecycle().RestartIdle(dry) }
func (d *Daemon) RestartStatus(id string) model.RestartResult {
	return d.lifecycle().RestartStatus(id)
}
func (d *Daemon) uniqueTitle(base string) string    { return d.lifecycle().uniqueTitle(base) }
func (d *Daemon) markLost(ids []string, why string) { d.lifecycle().MarkLost(ids, why) }
func (d *Daemon) restoreSignal() chan struct{}      { return d.lifecycle().restoreSignal() }
func (d *Daemon) AutoRestores(ctx context.Context)  { d.lifecycle().AutoRestores(ctx) }

// state is the deck as the daemon reads it.
func (d *Daemon) state() model.State {
	if d.Deck != nil {
		return d.Deck.Snapshot()
	}
	return deck.New(d.Store).Snapshot()
}

var errWatched = errors.New("made-up: the deck doesn't run this agent")

// restoreSettingAuto reads the restore setting as the daemon does: "auto"
// in config.json.
func restoreSettingAuto() bool {
	var c struct {
		Restore string `json:"restore"`
	}
	b, _ := os.ReadFile(paths.Config())
	_ = json.Unmarshal(b, &c)
	return c.Restore == "auto"
}

// The tmux server and the agents' processes, as the restart tests replace
// them (newRestartTmux): nothing runs until a test says so.
var (
	rsPanePID = func(name string) int { return 0 }
	rsSend    = func(name, literal string, keys ...string) error { return nil }
	rsKill    = func(name string) error { return nil }
	rsHas     = func(name string) bool { return false }
	rsNew     = func(name, dir string, env, argv []string) error { return errors.New("made-up: no tmux here") }
	rsAlive   = func(pid int) bool { return false }
)

// standInServer is the launcher's server over the variables above, read on
// every call so a test can swap one mid-way.
type standInServer struct{}

func (standInServer) Start(name, dir string, env, argv []string) error {
	return rsNew(name, dir, env, argv)
}
func (standInServer) Has(name string) bool    { return rsHas(name) }
func (standInServer) PanePID(name string) int { return rsPanePID(name) }
func (standInServer) Send(name, literal string, keys ...string) error {
	return rsSend(name, literal, keys...)
}
func (standInServer) Kill(name string) error    { return rsKill(name) }
func (standInServer) Alive(pid int) bool        { return rsAlive(pid) }
func (standInServer) Sessions() map[string]bool { return map[string]bool{} }
func (standInServer) Running() bool             { return false }

// standInCommands starts each tool as the daemon would, in a made-up login
// shell: every argument quoted as the shell sees it.
type standInCommands struct{}

func (c standInCommands) Claude(title string, acc launcher.Account, session []string) []string {
	inner := append([]string{"claude"}, session...)
	if title != "" {
		inner = append(inner, "-n", title)
	}
	return c.Login(inner)
}
func (standInCommands) Login(inner []string) []string {
	q := make([]string, len(inner))
	for i, a := range inner {
		q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return []string{"/bin/sh", "-lc", "exec " + strings.Join(q, " ")}
}
func (standInCommands) Shell() string          { return "/bin/sh" }
func (standInCommands) Env(id string) []string { return []string{"AGENTSTERM_ID=" + id} }
func (standInCommands) AccountOf(account, transcript string) launcher.Account {
	return launcher.Account{Name: account}
}
func (standInCommands) SimTranscript(id string) string { return "/made-up/sim/" + id + ".jsonl" }
