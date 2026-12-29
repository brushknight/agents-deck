package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/handoverget"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
)

// handover: POST /admin/v1/agents/{id}/handover {"folder", "account",
// "force", "yes", "plan"}: another machine's agent (<id>@<tag>) moves to
// this one; without a folder, "yes" confirms its project's folder here.
// With "plan", nothing moves: the answer says what the move would do and
// why it would be refused.
func (a *Admin) handover(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Folder  string `json:"folder"`
		Account string `json:"account"`
		Force   bool   `json:"force"`
		Yes     bool   `json:"yes"`
		Plan    bool   `json:"plan"`
	}
	m := agenthandover.MoveHereCommand{AgentID: r.PathValue("id"), Caller: a.caller(r)}
	if bus.Check(m) == nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil && err != io.EOF {
			writeErr(w, http.StatusBadRequest, `a handover's body is {"folder", "account", "force", "yes", "plan"}, all optional`)
			return
		}
	}
	m.Folder, m.Account, m.Force, m.Yes, m.Plan = body.Folder, body.Account, body.Force, body.Yes, body.Plan
	if res, ok := send[agenthandover.MoveHereCommand, agentsvc.Moved](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, res)
	}
}

// handovers: GET /admin/v1/handovers: the moves arriving here now, each
// with its step and the bytes of its archive fetched so far.
func (a *Admin) handovers(w http.ResponseWriter, r *http.Request) {
	q := handoverget.HandoverGetQuery{Caller: a.caller(r)}
	if res, ok := ask[handoverget.HandoverGetQuery, agentsvc.Arriving](a, w, r, q); ok {
		writeJSON(w, http.StatusOK, res)
	}
}
