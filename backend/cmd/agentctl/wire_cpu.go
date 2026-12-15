package main

import (
	"log"
	"os"

	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/proc"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/tmux"
)

// cpu starts the CPU meters and the CPU guard. The machine's meter (and
// its iostat) stops with the root context.
// needs: st, srv (with its Queue), adm, fleet, cfg
// sets: guard; adm.CPU, adm.CPUTop, srv.Guard, adm.Guard
func (w *wiring) cpu() {
	st, srv, adm, fleet, cfg := w.st, w.srv, w.adm, w.fleet, w.cfg

	meter := proc.NewCPUMeter()
	w.run("cpu meter", meter.Run)
	// The whole machine's CPU: one reader for the service's life, stopped
	// (its iostat killed) before serve returns.
	machine := proc.NewMachineMeter()
	w.run("machine meter", machine.Run)
	adm.CPU = func() proc.CPUReport {
		r := meter.Report()
		m := machine.Report()
		r.Machine = &m
		return r
	}
	adm.CPUTop = func(n int) proc.CPUTop {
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
	guard.Top = func() []proc.CPUUser { return adm.CPUTop(5).Users }
	guard.Changed, guard.Logf = st.Touch, log.Printf
	guard.Ended = adm.DropCPUOverride // a limit picked by hand is over: out of config.json
	guard.Set(cpuguard.FromConfig(cfg.CPUGuard))
	srv.Guard, adm.Guard = guard, guard
	w.run("cpu guard", guard.Run)

	w.guard = guard
}

// slower starts the slower, on a real deck only. A clean stop undoes
// background mode.
// needs: st, deckModel, adm, guard
// sets: guard.Slowed, guard.SlowedByYou, deckModel.Slow, adm.Slower
func (w *wiring) slower() {
	st, dm, adm, guard := w.st, w.deckModel, w.adm, w.guard

	// While busy, the heaviest agent runs in background mode (macOS). Undone
	// when calm and on a clean stop; after a crash, here on the next start.
	// A demo's agents have no processes: nothing to slow.
	slower := &cpuguard.Slower{Guard: guard, List: proc.Processes, File: paths.Slowed(), Self: os.Getpid(),
		Logf: log.Printf, Changed: st.Touch}
	slower.Agents = func() []proc.AgentTerminal {
		var live []store.Entry
		for _, e := range st.Entries() {
			if e.A.Status != model.Exited {
				live = append(live, e)
			}
		}
		return daemon.AgentTerminals(live, tmux.SessionTTYs())
	}
	slower.Recover()
	w.run("slower", slower.Run)
	guard.Slowed, guard.SlowedByYou, dm.Slow, adm.Slower = slower.Slowed, slower.SlowedByYou, deck.SlowFunc(slower.Use), slower
	w.onStop(slower.Stop)
}
