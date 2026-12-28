package admin

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/systemget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	diagsvc "github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
)

// SystemNow is the status line's numbers, as this computer sees them.
func (a *Admin) SystemNow() diagsvc.System { return diagsvc.StatusOf(statusFacts{a}.Status()) }

// system asks the status line's query, as the caller the listener checked.
func (a *Admin) system(w http.ResponseWriter, r *http.Request) {
	if s, ok := ask[systemget.SystemGetQuery, diagsvc.System](a, w, r, systemget.SystemGetQuery{Caller: a.caller(r)}); ok {
		writeJSON(w, http.StatusOK, s)
	}
}

// statusFacts is what the status line counts: the boards, the ports, the
// updater and the CPU guard, read in that order.
type statusFacts struct{ a *Admin }

func (x statusFacts) Status() deckfacts.Status {
	a := x.a
	st := deckfacts.Status{Version: a.Version, Platform: a.Platform, Install: a.Install, Started: a.Started,
		ConfigProblem: a.ConfigProblem, FeedProblem: a.FeedProblem}
	if a.FolderProblem != nil {
		st.FolderProblem = a.FolderProblem()
	}
	for _, d := range a.deviceRows() {
		st.Boards = append(st.Boards, statusBoard(d))
	}
	for _, p := range a.portRows() {
		st.Ports = append(st.Ports, p.State)
	}
	u := a.updates().State()
	st.Update = deckfacts.Update{State: u.State, Version: u.Version}
	if a.TmuxQuiet != nil {
		st.TmuxQuiet = a.TmuxQuiet()
	}
	if a.HerdrMachines != nil {
		st.HerdrMachines = a.HerdrMachines()
	}
	if a.Clocks != nil {
		st.Clocks = a.Clocks()
	}
	if a.WorkspaceFacts != nil {
		st.Workspace = a.WorkspaceFacts()
	}
	if a.Guard != nil {
		if g, ok := a.Guard.State(); ok {
			st.CPU = &g
		}
	}
	return st
}

// statusBoard is a board's row as the status line counts it: its state,
// whether it is online, whether an update is offered for it, and its
// firmware status.
func statusBoard(d boarddesk.DeviceRow) deckfacts.StatusBoard {
	b := deckfacts.StatusBoard{State: d.State, Online: d.Online, Offered: d.Update != nil}
	if d.Status != nil {
		b.Firmware = d.Status.State
	}
	return b
}
