package app

import (
	"encoding/json"
	"log"
	"os"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/cpumeter"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	cpuguardrule "github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/demo"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// CPUDeps is what the CPU meters and the guard need.
type CPUDeps struct {
	Store    *store.Store
	Server   *server.Server // with its Queue
	Admin    *admin.Admin
	Fleet    *demo.Demo // nil on a real deck
	CPUGuard json.RawMessage
}

// CPUModule is the CPU guard. It sets Admin.CPU, Admin.CPUTop, Server.Guard
// and Admin.Guard.
type CPUModule struct {
	Guard *cpuguard.Guard
}

// NewCPUModule starts the CPU meters and the CPU guard. The machine's meter
// (and its iostat) stops with the root context.
func NewCPUModule(r *runner, d CPUDeps) *CPUModule {
	st, srv, adm, fleet := d.Store, d.Server, d.Admin, d.Fleet

	meter := proc.NewCPUMeter()
	r.run("cpu meter", meter.Run)
	// The whole machine's CPU: one reader for the service's life, stopped
	// (its iostat killed) before the app's Run returns.
	machine := proc.NewMachineMeter()
	r.run("machine meter", machine.Run)
	adm.CPU = func() cpumeter.Report {
		rep := meter.Report()
		m := machine.Report()
		rep.Machine = &m
		return rep
	}
	adm.CPUTop = func(n int) cpumeter.Top {
		var panes map[string]string
		if fleet == nil { // a demo's agents have no terminals
			panes = tmux.SessionTTYs()
		}
		return proc.TopUsers(daemon.AgentTerminals(st.Entries(), panes), n)
	}
	// The CPU guard: while the computer is busy it warns, and holds queued
	// prompts and start_agent over MCP.
	guard := cpuguard.New(machine)
	guard.Queued = func() (n int) {
		for _, c := range srv.Queue.Agents() {
			n += c
		}
		return n
	}
	guard.Top = func() []cpumeter.User { return adm.CPUTop(5).Users }
	guard.Changed, guard.Logf = st.Touch, log.Printf
	guard.Ended = adm.DropCPUOverride // a limit picked by hand is over: out of config.json
	guard.Set(cpuguardrule.FromConfig(d.CPUGuard))
	srv.Guard, adm.Guard = guard, guard
	r.run("cpu guard", guard.Run)

	return &CPUModule{Guard: guard}
}

func (a *App) wireCPU() {
	a.cpu = NewCPUModule(&a.runner, CPUDeps{Store: a.agents.Store, Server: a.web.Server, Admin: a.admin.Admin,
		Fleet: a.agents.Fleet, CPUGuard: a.cfg.CPUGuard})
}

// slower starts the slower, on a real deck only. A clean stop undoes
// background mode. It sets Guard.Slowed, Guard.SlowedByYou, Deck.Slow and
// Admin.Slower.
func (m *CPUModule) slower(r *runner, st *store.Store, dm *deck.Model, adm *admin.Admin) {
	guard := m.Guard

	// While busy, the heaviest agent runs in background mode (macOS). Undone
	// when calm and on a clean stop; after a crash, here on the next start.
	// A demo's agents have no processes: nothing to slow.
	slower := &cpuguard.Slower{Guard: guard, List: proc.Processes, File: paths.Slowed(), Self: os.Getpid(),
		Logf: log.Printf, Changed: st.Touch}
	slower.Agents = func() []cpuguardrule.Terminal {
		var live []sessions.Entry
		for _, e := range st.Entries() {
			if e.A.Status != model.Exited {
				live = append(live, e)
			}
		}
		return daemon.AgentTerminals(live, tmux.SessionTTYs())
	}
	slower.Recover()
	r.run("slower", slower.Run)
	guard.Slowed, guard.SlowedByYou, dm.Slow, adm.Slower = slower.Slowed, slower.SlowedByYou, deck.SlowFunc(slower.Use), slower
	r.onStop(slower.Stop)
}

func (a *App) wireSlower() { a.cpu.slower(&a.runner, a.agents.Store, a.agents.Deck, a.admin.Admin) }
