package admin

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/cpurelease"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/cpuslow"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/cpuget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/cpumeter"
	cpusvc "github.com/brushknight/agents-deck/backend/internal/application/services/cpu"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// The CPU page is the CPU service's (services/cpu): every route here asks
// its query or sends its command marked Local, as the caller the listener
// checked. The meters (CPU, CPUTop), the guard and background mode
// (Guard, Slower) are its adapters, read when a call runs.

// cpuService is the CPU service over this API's fields.
func (a *Admin) cpuService() *cpusvc.Service {
	return cpusvc.NewService(cpusvc.Deps{
		Meter: cpuMeter{a},
		Guard: func() cpumeter.Guard {
			if a.Guard == nil {
				return nil
			}
			return a.Guard
		},
		Slower: func() cpumeter.Slower {
			if a.Slower == nil {
				return nil
			}
			return a.Slower
		},
	})
}

// cpu: GET /admin/v1/cpu[?top=N], the service's CPU use and its helpers',
// the whole machine's, and with top its N biggest users.
func (a *Admin) cpu(w http.ResponseWriter, r *http.Request) {
	q := cpuget.CPUGetQuery{Top: r.URL.Query().Get("top"), Caller: a.caller(r)}
	if rep, ok := ask[cpuget.CPUGetQuery, proc.CPUReport](a, w, r, q); ok {
		writeJSON(w, http.StatusOK, rep)
	}
}

// cpuRelease: POST /admin/v1/cpu/release is Send them now: the CPU guard
// stops holding queued prompts until the computer is calm again.
func (a *Admin) cpuRelease(w http.ResponseWriter, r *http.Request) {
	if g, ok := send[cpurelease.CPUReleaseCommand, cpuguard.State](a, w, r, cpurelease.CPUReleaseCommand{Caller: a.caller(r)}); ok {
		writeJSON(w, http.StatusOK, g)
	}
}

// cpuSlow: POST /admin/v1/cpu/slow/{id} is Slow it (background mode for
// the agent while the computer is busy), .../full-speed/{id} is Full speed
// (out of it until the next busy spell). Both answer the guard, as release.
func (a *Admin) cpuSlow(slow bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, by := r.PathValue("id"), a.caller(r)
		var g cpuguard.State
		var ok bool
		if slow {
			g, ok = send[cpuslow.CPUSlowCommand, cpuguard.State](a, w, r, cpuslow.CPUSlowCommand{AgentID: id, Caller: by})
		} else {
			g, ok = send[cpuslow.CPUFullSpeedCommand, cpuguard.State](a, w, r, cpuslow.CPUFullSpeedCommand{AgentID: id, Caller: by})
		}
		if ok {
			writeJSON(w, http.StatusOK, g)
		}
	}
}

// cpuMeter is the CPU as CPU and CPUTop read it.
type cpuMeter struct{ a *Admin }

func (m cpuMeter) Counts() bool            { return m.a.CPU != nil }
func (m cpuMeter) Report() cpumeter.Report { return m.a.CPU() }
func (m cpuMeter) Top(n int) (cpumeter.Top, bool) {
	if m.a.CPUTop == nil {
		return cpumeter.Top{}, false
	}
	return m.a.CPUTop(n), true
}
